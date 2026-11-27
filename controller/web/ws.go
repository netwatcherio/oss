package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"netwatcher-controller/internal/agent"
	"netwatcher-controller/internal/lookup"
	probe "netwatcher-controller/internal/probe"
	"netwatcher-controller/internal/speedtest"
	"netwatcher-controller/internal/users"
	"strconv"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	gorillaWs "github.com/gorilla/websocket"
	"github.com/kataras/neffos"
	"github.com/kataras/neffos/gorilla"
	log "github.com/sirupsen/logrus"
)

// WebSocket connection settings for improved stability
const (
	// Time allowed to write a message to the peer
	writeWait = 60 * time.Second

	// Time allowed to read the next pong message from the peer
	pongWait = 90 * time.Second

	// Send pings to peer with this period (must be less than pongWait)
	pingPeriod = 30 * time.Second

	// Maximum message size allowed from peer
	maxMessageSize = 512 * 1024 // 512KB
)

// agentUpgrader is a custom upgrader with proper buffer sizes for agent connections
var agentUpgrader = gorillaWs.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
	CheckOrigin: func(r *http.Request) bool {
		return true // Allow all origins for agent connections
	},
	HandshakeTimeout: 10 * time.Second,
}

// Expected headers for WS:
//
//	X-Workspace-ID: <uint>
//	X-Agent-ID:     <uint>
//	X-Agent-PSK:    <string>
//
// If valid, we attach agent/workspace IDs to the connection state for use in events.

// setupNeffosServers creates neffos WebSocket servers for agent and panel connections.
// Returns the servers as http.Handlers — they MUST be served by a net/http server
// (not Fiber) because gorilla/websocket requires http.Hijacker for upgrades.
func setupNeffosServers(db *gorm.DB, ch *sql.DB) (agentServer *neffos.Server, panelServer *neffos.Server) {
	// Agent WebSocket server - uses PSK header auth with custom upgrader for stability
	agentServer = neffos.New(
		gorilla.Upgrader(agentUpgrader),
		getAgentWebsocketEvents(db, ch),
	)

	agentServer.OnConnect = func(c *neffos.Conn) error {
		r := c.Socket().Request()

		wsIDStr := r.Header.Get("X-Workspace-ID")
		agIDStr := r.Header.Get("X-Agent-ID")
		psk := r.Header.Get("X-Agent-PSK")

		if wsIDStr == "" || agIDStr == "" || psk == "" {
			return errors.New("unauthorized: missing X-Workspace-ID, X-Agent-ID, or X-Agent-PSK headers")
		}

		wsID64, err := strconv.ParseUint(strings.TrimSpace(wsIDStr), 10, 64)
		if err != nil {
			return errors.New("unauthorized: invalid workspace id")
		}
		agID64, err := strconv.ParseUint(strings.TrimSpace(agIDStr), 10, 64)
		if err != nil {
			return errors.New("unauthorized: invalid agent id")
		}

		a, err := agent.AuthenticateWithPSK(context.TODO(), db, uint(wsID64), uint(agID64), psk)
		if err != nil {
			// Check if agent was deleted - return proper error to signal deactivation
			if errors.Is(err, agent.ErrAgentDeleted) {
				log.Infof("WS: Agent %d/%d attempted connect after deletion", wsID64, agID64)
				return errors.New("agent_deleted: agent has been removed from workspace")
			}
			// Check for transient server errors (DB down, storage full, etc.)
			// Return 503 so agents know to retry instead of deactivating
			if errors.Is(err, agent.ErrServerError) {
				log.Warnf("WS: Agent %d/%d auth failed due to server error: %v", wsID64, agID64, err)
				return errors.New("service unavailable: server error")
			}
			return errors.New("unauthorized: invalid psk")
		}

		_ = agent.UpdateAgentSeen(context.TODO(), db, a.ID, time.Now())

		// Get client IP from request headers
		clientIP := lookup.GetClientIPFromHeaders(
			r.RemoteAddr,
			r.Header.Get("X-Forwarded-For"),
			r.Header.Get("X-Real-Ip"),
		)

		// Store session data in the Connection state (safe for long-lived access)
		c.Set("agent_id", a.ID)
		c.Set("workspace_id", a.WorkspaceID)
		c.Set("client_type", "agent")
		c.Set("conn_id", c.ID())
		c.Set("client_ip", clientIP)

		log.Infof("WS auth ok — agent %d (ws %d) conn_id=%s", a.ID, a.WorkspaceID, c.ID())
		return nil
	}

	// Panel WebSocket server - uses JWT query param auth (browsers can't send headers)
	panelServer = neffos.New(
		gorilla.DefaultUpgrader,
		getPanelWebsocketEvents(db, ch),
	)

	panelServer.OnConnect = func(c *neffos.Conn) error {
		r := c.Socket().Request()

		// Get JWT from query param (browsers can't send Authorization header with WebSocket)
		token := r.URL.Query().Get("token")
		if token == "" {
			// Fallback to Authorization header (for non-browser clients)
			authHeader := r.Header.Get("Authorization")
			if strings.HasPrefix(authHeader, "Bearer ") {
				token = strings.TrimPrefix(authHeader, "Bearer ")
			}
		}

		if token == "" {
			return errors.New("unauthorized: missing token query param or Authorization header")
		}

		u, sess, err := users.GetUserFromToken(context.Background(), db, token)
		if err != nil {
			return errors.New("unauthorized: invalid jwt token")
		}

		// Store session data in the Connection state
		c.Set("user_id", u.ID)
		c.Set("session_id", sess.SessionID)
		c.Set("client_type", "panel")

		log.Infof("WS auth ok — panel user %d (session %d) connected as %s", u.ID, sess.SessionID, c.ID())
		return nil
	}

	return agentServer, panelServer
}

// getAgentWebsocketEvents returns the namespace events for agent connections
func getAgentWebsocketEvents(db *gorm.DB, ch *sql.DB) neffos.Namespaces {
	return neffos.Namespaces{
		"agent": neffos.Events{
			neffos.OnNamespaceConnected: func(nsConn *neffos.NSConn, msg neffos.Message) error {
				// Retrieve agent info from Connection state (set in OnConnect)
				aid, _ := nsConn.Conn.Get("agent_id").(uint)
				wsid, _ := nsConn.Conn.Get("workspace_id").(uint)
				connID := nsConn.Conn.Get("conn_id").(string)
				clientIP := nsConn.Conn.Get("client_ip").(string)

				log.Infof("[NS_CONNECT] agent=%d ws=%d conn_id=%s ip=%s ns=%s", aid, wsid, connID, clientIP, msg.Namespace)

				// Register with AgentHub with full metadata for debugging
				GetAgentHub().RegisterAgentWithInfo(AgentConnectionInfo{
					AgentID:     aid,
					WorkspaceID: wsid,
					ConnID:      connID,
					ClientIP:    clientIP,
					ConnectedAt: time.Now(),
					conn:        nsConn,
				})

				return nil
			},
			neffos.OnNamespaceDisconnect: func(nsConn *neffos.NSConn, msg neffos.Message) error {
				aid, _ := nsConn.Conn.Get("agent_id").(uint)
				connID := nsConn.Conn.Get("conn_id").(string)

				// Unregister from AgentHub - pass connection to prevent race condition
				// where old disconnect removes newly registered connection
				GetAgentHub().UnregisterAgent(aid, nsConn)

				log.Infof("[NS_DISCONNECT] agent=%d conn_id=%s ns=%s", aid, connID, msg.Namespace)
				return nil
			},

			// Deactivate handler - sent when agent is deleted from panel
			"deactivate": func(nsConn *neffos.NSConn, msg neffos.Message) error {
				log.Debugf("[%s] received deactivate ack", nsConn)
				return nil
			},

			// Ping/heartbeat handler
			"ping": func(nsConn *neffos.NSConn, msg neffos.Message) error {
				aid, _ := nsConn.Conn.Get("agent_id").(uint)
				if aid == 0 {
					return errors.New("unauthorized: no agent in connection state")
				}

				if err := agent.UpdateAgentSeen(context.TODO(), db, aid, time.Now()); err != nil {
					log.WithError(err).Warnf("[ping] failed to update last_seen for agent %d", aid)
				}

				nsConn.Emit("pong", []byte(`{"ok":true}`))
				return nil
			},

			"version": func(nsConn *neffos.NSConn, msg neffos.Message) error {
				var versionData = struct {
					Version string `json:"version"`
				}{}

				aid, _ := nsConn.Conn.Get("agent_id").(uint)
				if aid == 0 {
					return errors.New("unauthorized: no agent in connection state")
				}

				log.Infof("[%s] received version update message [%s]: %s", nsConn, msg.Namespace, msg.Body)

				a, err := agent.GetAgentByID(context.TODO(), db, aid)
				if err != nil {
					log.Error(err)
					return err
				}
				if err := json.Unmarshal(msg.Body, &versionData); err != nil {
					log.Error(err)
					return err
				}

				if err := agent.UpdateAgentVersion(context.TODO(), db, a.ID, versionData.Version); err != nil {
					log.Error(err)
				}

				nsConn.Emit("version", []byte("ok"))
				return nil
			},

			"probe_get": func(nsConn *neffos.NSConn, msg neffos.Message) error {
				aid, _ := nsConn.Conn.Get("agent_id").(uint)
				if aid == 0 {
					return errors.New("unauthorized: no agent in connection state")
				}

				// Building the list can take a while for TrafficSim servers
				// (one expansion per client probe). neffos handles an
				// agent's messages one at a time, so doing it inline stalls
				// every probe_post from that agent behind it. Build in the
				// background, at most one build per agent at a time.
				// Keyed by connection so a reconnecting agent isn't made to
				// wait for a build still running for its old connection.
				inflightKey := nsConn.Conn.ID()
				if _, busy := probeGetInFlight.LoadOrStore(inflightKey, struct{}{}); busy {
					log.Debugf("[probe_get] agent %d: previous request still building, skipping", aid)
					return nil
				}
				go func() {
					defer probeGetInFlight.Delete(inflightKey)
					ctx, cancel := context.WithTimeout(context.Background(), probeGetBuildTimeout)
					defer cancel()
					payload, err := buildProbeGetPayload(ctx, db, ch, aid)
					if err != nil {
						log.Errorf("[probe_get] agent %d: %v", aid, err)
						return
					}
					nsConn.Emit("probe_get", payload)
				}()
				return nil
			},

			"probe_post": func(nsConn *neffos.NSConn, msg neffos.Message) error {
				aid, _ := nsConn.Conn.Get("agent_id").(uint)
				if aid == 0 {
					return errors.New("unauthorized: no agent in connection state")
				}
				wsid, _ := nsConn.Conn.Get("workspace_id").(uint)
				connID := nsConn.Conn.Get("conn_id").(string)

				var pp probe.ProbeData
				if err := json.Unmarshal(msg.Body, &pp); err != nil {
					log.Error(err)
					return err
				}

				pp.AgentID = aid
				if pp.CreatedAt.IsZero() {
					pp.CreatedAt = time.Now()
				}
				pp.ReceivedAt = time.Now()

				// Agents with a fast clock (e.g. an hour ahead after a missed
				// DST change) stamp data in the future, which puts it outside
				// every "last N minutes" graph window. Data can legitimately
				// arrive late (backlogs, retry queues) but never early, so
				// only future timestamps are corrected.
				pp.CreatedAt = clampFutureCreatedAt(pp.CreatedAt, pp.ReceivedAt, aid)

				targetInfo := pp.Target
				if pp.TargetAgent > 0 {
					targetInfo = fmt.Sprintf("agent:%d", pp.TargetAgent)
				}
				log.Debugf("[probe_post] agent=%d probe=%d type=%s target=%s",
					aid, pp.ProbeID, pp.Type, targetInfo)

				if pp.ProbeID != 0 {
					p, err := probe.GetByID(context.TODO(), db, pp.ProbeID)
					if err == nil && p != nil {
						pp.ProbeAgentID = p.AgentID

						if pp.Type == probe.TypeNetInfo && p.AgentID != aid {
							log.Errorf("[SESSION_INTEGRITY] NETINFO probe %d owned by agent %d but submitted by agent %d (conn_id=%s, ws=%d)",
								pp.ProbeID, p.AgentID, aid, connID, wsid)
						}

						if pp.TargetAgent == 0 && len(p.Targets) > 0 {
							if aid == p.AgentID && p.Targets[0].AgentID != nil {
								pp.TargetAgent = *p.Targets[0].AgentID
							} else if p.Targets[0].AgentID != nil && aid == *p.Targets[0].AgentID {
								pp.TargetAgent = p.AgentID
							}
						}
					}
				} else {
					pp.ProbeAgentID = aid
				}

				err := agent.UpdateAgentSeen(context.TODO(), db, pp.AgentID, time.Now())
				if err != nil {
					return err
				}

				if err := probe.Dispatch(context.TODO(), pp); err != nil {
					log.Errorf("probe_post dispatch: %v", err)
					return err
				}

				broadcastData := ProbeDataBroadcast{
					WorkspaceID:  wsid,
					ProbeID:      pp.ProbeID,
					AgentID:      pp.AgentID,
					ProbeAgentID: pp.ProbeAgentID,
					TargetAgent:  pp.TargetAgent,
					Type:         string(pp.Type),
					Payload:      pp.Payload,
					CreatedAt:    pp.CreatedAt.Format(time.RFC3339),
					Target:       pp.Target,
					Triggered:    pp.Triggered,
				}

				GetPanelHub().Broadcast(broadcastData)
				GetRawPanelHub().BroadcastRaw(broadcastData)
				GetRawShareHub().BroadcastToShare(pp.AgentID, broadcastData)

				nsConn.Emit("probe_post_ok", []byte(`{"ok":true}`))
				return nil
			},

			"speedtest_servers": func(nsConn *neffos.NSConn, msg neffos.Message) error {
				aid, _ := nsConn.Conn.Get("agent_id").(uint)
				if aid == 0 {
					return errors.New("unauthorized: no agent in connection state")
				}

				log.Infof("[%s] received speedtest_servers from agent %d", nsConn, aid)

				var servers []speedtest.ServerInput
				if err := json.Unmarshal(msg.Body, &servers); err != nil {
					log.Errorf("speedtest_servers unmarshal: %v", err)
					return err
				}

				if err := speedtest.UpsertServersForAgent(context.TODO(), db, aid, servers); err != nil {
					log.Errorf("speedtest_servers upsert: %v", err)
					return err
				}

				log.Infof("[%s] stored %d speedtest servers for agent %d", nsConn, len(servers), aid)
				nsConn.Emit("speedtest_servers_ok", []byte(`{"ok":true}`))
				return nil
			},

			"speedtest_queue_get": func(nsConn *neffos.NSConn, msg neffos.Message) error {
				aid, _ := nsConn.Conn.Get("agent_id").(uint)
				if aid == 0 {
					return errors.New("unauthorized: no agent in connection state")
				}

				if expired, err := speedtest.ExpirePendingItems(context.TODO(), db); err != nil {
					log.Warnf("speedtest_queue_get: expire error: %v", err)
				} else if expired > 0 {
					log.Infof("speedtest_queue_get: expired %d items", expired)
				}

				a, err := agent.GetAgentByID(context.TODO(), db, aid)
				if err != nil {
					log.Errorf("speedtest_queue_get: get agent: %v", err)
					return err
				}

				if err := agent.UpdateAgentSeen(context.TODO(), db, a.ID, time.Now()); err != nil {
					log.Warnf("speedtest_queue_get: update seen: %v", err)
				}

				items, err := speedtest.ListPendingForAgent(context.TODO(), db, aid)
				if err != nil {
					log.Errorf("speedtest_queue_get: %v", err)
					return err
				}

				payload, err := json.Marshal(items)
				if err != nil {
					return err
				}

				nsConn.Emit("speedtest_queue", payload)
				return nil
			},

			"speedtest_result": func(nsConn *neffos.NSConn, msg neffos.Message) error {
				aid, _ := nsConn.Conn.Get("agent_id").(uint)
				if aid == 0 {
					return errors.New("unauthorized: no agent in connection state")
				}

				log.Infof("[%s] received speedtest_result from agent %d: %s", nsConn, aid, msg.Body)

				var result struct {
					QueueID uint            `json:"queue_id"`
					Success bool            `json:"success"`
					Error   string          `json:"error,omitempty"`
					Data    json.RawMessage `json:"data,omitempty"`
				}
				if err := json.Unmarshal(msg.Body, &result); err != nil {
					log.Errorf("speedtest_result unmarshal: %v", err)
					return err
				}

				if result.Success {
					queueItem, err := speedtest.GetQueueItem(context.TODO(), db, result.QueueID)
					if err != nil {
						log.Errorf("speedtest_result get queue item %d: %v", result.QueueID, err)
					}

					if err := speedtest.MarkCompleted(context.TODO(), db, result.QueueID); err != nil {
						log.Errorf("speedtest_result mark completed for queue %d: %v", result.QueueID, err)
					} else {
						log.Infof("speedtest_result: marked queue item %d as completed", result.QueueID)
					}

					if queueItem != nil {
						GetRawPanelHub().BroadcastSpeedtestUpdate(SpeedtestUpdate{
							QueueID:     result.QueueID,
							WorkspaceID: queueItem.WorkspaceID,
							AgentID:     aid,
							Status:      "completed",
							ServerID:    queueItem.ServerID,
							ServerName:  queueItem.ServerName,
						})
					}

					if len(result.Data) > 0 && queueItem != nil {
						pp := probe.ProbeData{
							Type:       probe.TypeSpeedtest,
							AgentID:    aid,
							ProbeID:    0,
							Payload:    result.Data,
							CreatedAt:  time.Now(),
							ReceivedAt: time.Now(),
							Target:     queueItem.ServerID,
						}

						if err := probe.Dispatch(context.TODO(), pp); err != nil {
							log.Errorf("speedtest_result dispatch: %v", err)
						}
					}
				} else {
					queueItem, _ := speedtest.GetQueueItem(context.TODO(), db, result.QueueID)

					if err := speedtest.MarkFailed(context.TODO(), db, result.QueueID, result.Error); err != nil {
						log.Errorf("speedtest_result mark failed for queue %d: %v", result.QueueID, err)
					} else {
						log.Infof("speedtest_result: marked queue item %d as failed: %s", result.QueueID, result.Error)
					}

					if queueItem != nil {
						GetRawPanelHub().BroadcastSpeedtestUpdate(SpeedtestUpdate{
							QueueID:     result.QueueID,
							WorkspaceID: queueItem.WorkspaceID,
							AgentID:     aid,
							Status:      "failed",
							Error:       result.Error,
							ServerID:    queueItem.ServerID,
							ServerName:  queueItem.ServerName,
						})
					}
				}

				nsConn.Emit("speedtest_result_ok", []byte(`{"ok":true}`))
				return nil
			},
		},
	}
}

// getPanelWebsocketEvents returns the namespace events for panel connections
func getPanelWebsocketEvents(db *gorm.DB, ch *sql.DB) neffos.Namespaces {
	return neffos.Namespaces{
		"panel": neffos.Events{
			neffos.OnNamespaceConnected: func(nsConn *neffos.NSConn, msg neffos.Message) error {
				uid, _ := nsConn.Conn.Get("user_id").(uint)
				clientType, _ := nsConn.Conn.Get("client_type").(string)

				if clientType != "panel" {
					return errors.New("unauthorized: panel namespace requires JWT auth")
				}

				GetPanelHub().RegisterConnection(nsConn.Conn.ID(), nsConn)

				log.Infof("[panel] user %d connected to panel namespace", uid)
				return nil
			},

			neffos.OnNamespaceDisconnect: func(nsConn *neffos.NSConn, msg neffos.Message) error {
				GetPanelHub().UnregisterConnection(nsConn.Conn.ID())
				log.Infof("[panel] %s disconnected from panel namespace", nsConn.Conn.ID())
				return nil
			},

			"subscribe": func(nsConn *neffos.NSConn, msg neffos.Message) error {
				uid, _ := nsConn.Conn.Get("user_id").(uint)
				if uid == 0 {
					return errors.New("unauthorized: no user in context")
				}

				var sub struct {
					WorkspaceID uint `json:"workspace_id"`
					ProbeID     uint `json:"probe_id"`
				}
				if err := json.Unmarshal(msg.Body, &sub); err != nil {
					log.Errorf("[panel] subscribe unmarshal error: %v", err)
					return err
				}

				GetPanelHub().Subscribe(nsConn.Conn.ID(), sub.WorkspaceID, sub.ProbeID)

				nsConn.Emit("subscribe_ok", []byte(`{"ok":true}`))
				log.Infof("[panel] user %d subscribed to workspace %d probe %d", uid, sub.WorkspaceID, sub.ProbeID)
				return nil
			},

			"unsubscribe": func(nsConn *neffos.NSConn, msg neffos.Message) error {
				var sub struct {
					WorkspaceID uint `json:"workspace_id"`
					ProbeID     uint `json:"probe_id"`
				}
				if err := json.Unmarshal(msg.Body, &sub); err != nil {
					log.Errorf("[panel] unsubscribe unmarshal error: %v", err)
					return err
				}

				GetPanelHub().Unsubscribe(nsConn.Conn.ID(), sub.WorkspaceID, sub.ProbeID)

				nsConn.Emit("unsubscribe_ok", []byte(`{"ok":true}`))
				return nil
			},
		},
	}
}

// probeGetInFlight tracks connections whose probe list is currently being built.
var probeGetInFlight sync.Map // connection ID (string) -> struct{}

// probeGetBuildTimeout bounds a single probe list build.
const probeGetBuildTimeout = 2 * time.Minute

// buildProbeGetPayload builds the JSON probe list sent in reply to probe_get.
func buildProbeGetPayload(ctx context.Context, db *gorm.DB, ch *sql.DB, aid uint) ([]byte, error) {
	a, err := agent.GetAgentByID(ctx, db, aid)
	if err != nil {
		return nil, err
	}
	if err := agent.UpdateAgentSeen(ctx, db, a.ID, time.Now()); err != nil {
		log.Error(err)
	}

	start := time.Now()
	ownedP, err := probe.ListForAgent(ctx, db, ch, a.ID)
	if err != nil {
		log.Errorf("probe_get: %v", err)
	}

	typeCounts := make(map[string]int)
	var probeIDs []uint
	for _, p := range ownedP {
		typeCounts[string(p.Type)]++
		probeIDs = append(probeIDs, p.ID)
	}
	took := time.Since(start)
	if took > 10*time.Second {
		log.Warnf("[probe_get] agent %d: building %d probes took %v", a.ID, len(ownedP), took.Round(time.Millisecond))
	}
	log.Infof("[probe_get] agent %d: sending %d probes %v (IDs: %v, built in %v)", a.ID, len(ownedP), typeCounts, probeIDs, took.Round(time.Millisecond))

	return json.Marshal(ownedP)
}

// maxFutureSkew is how far ahead of the controller's clock an agent timestamp
// may be before it is replaced with the receive time.
const maxFutureSkew = 2 * time.Minute

// clampFutureCreatedAt returns createdAt, or receivedAt if createdAt is more
// than maxFutureSkew in the future.
func clampFutureCreatedAt(createdAt, receivedAt time.Time, agentID uint) time.Time {
	if createdAt.After(receivedAt.Add(maxFutureSkew)) {
		log.Debugf("[probe_post] agent=%d clock ahead by %v, using receive time", agentID, createdAt.Sub(receivedAt).Round(time.Second))
		return receivedAt
	}
	return createdAt
}
