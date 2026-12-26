package web

import (
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"

	"netwatcher-controller/internal/probe"
	"netwatcher-controller/internal/share"
)

// RawShareHub manages raw WebSocket connections for share-link authenticated clients
type RawShareHub struct {
	mu    sync.RWMutex
	conns map[string]*RawShareConn

	// Subscriptions by agentID -> probeID -> set of connection IDs
	subscriptions map[uint]map[uint]map[string]struct{}
}

type RawShareConn struct {
	ID      string
	Token   string
	AgentID uint
	Conn    *websocket.Conn
	Send    chan []byte
}

// Global share hub
var rawShareHub = &RawShareHub{
	conns:         make(map[string]*RawShareConn),
	subscriptions: make(map[uint]map[uint]map[string]struct{}),
}

// GetRawShareHub returns the global share hub
func GetRawShareHub() *RawShareHub {
	return rawShareHub
}

// setupRawShareWS returns an http.Handler for the share-link WebSocket endpoint.
// It must be served by a net/http server (not Fiber) for Hijacker support.
func setupRawShareWS(db *gorm.DB) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := r.URL.Query().Get("token")
		password := r.URL.Query().Get("password")

		if token == "" {
			http.Error(w, `{"error":"missing token"}`, http.StatusUnauthorized)
			return
		}

		link, err := share.Validate(r.Context(), db, share.ValidateInput{
			Token:    token,
			Password: password,
		})
		if err != nil {
			http.Error(w, `{"error":"`+err.Error()+`"}`, http.StatusUnauthorized)
			return
		}

		ws, err := rawUpgrader.Upgrade(w, r, nil)
		if err != nil {
			log.Errorf("[RawShareWS] Upgrade error: %v", err)
			return
		}

		connID := r.Header.Get("Sec-WebSocket-Key")
		if connID == "" {
			connID = time.Now().Format(time.RFC3339Nano)
		}

		conn := &RawShareConn{
			ID:      connID,
			Token:   token,
			AgentID: link.AgentID,
			Conn:    ws,
			Send:    make(chan []byte, 256),
		}

		rawShareHub.Register(conn)
		log.Infof("[RawShareWS] Share token connected for agent %d as %s", link.AgentID, connID)

		// Auto-subscribe to this agent's probes
		rawShareHub.Subscribe(connID, link.AgentID, 0)

		go conn.writePump()
		conn.readPump(rawShareHub)
	})
}

// Register adds a connection to the hub
func (h *RawShareHub) Register(conn *RawShareConn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.conns[conn.ID] = conn
}

// Unregister removes a connection from the hub
func (h *RawShareHub) Unregister(connID string) {
	h.mu.Lock()
	defer h.mu.Unlock()

	for agentID, probeMap := range h.subscriptions {
		for probeID, connMap := range probeMap {
			delete(connMap, connID)
			if len(connMap) == 0 {
				delete(probeMap, probeID)
			}
		}
		if len(probeMap) == 0 {
			delete(h.subscriptions, agentID)
		}
	}

	if conn, ok := h.conns[connID]; ok {
		close(conn.Send)
		delete(h.conns, connID)
	}
}

// Subscribe adds a subscription
func (h *RawShareHub) Subscribe(connID string, agentID, probeID uint) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if _, ok := h.subscriptions[agentID]; !ok {
		h.subscriptions[agentID] = make(map[uint]map[string]struct{})
	}
	if _, ok := h.subscriptions[agentID][probeID]; !ok {
		h.subscriptions[agentID][probeID] = make(map[string]struct{})
	}
	h.subscriptions[agentID][probeID][connID] = struct{}{}
}

// BroadcastToShare sends probe data to share-link clients subscribed to this agent
func (h *RawShareHub) BroadcastToShare(agentID uint, data ProbeDataBroadcast) {
	if !isPublicResultType(probe.Type(data.Type)) {
		return
	}

	h.mu.RLock()
	defer h.mu.RUnlock()

	recipients := make(map[string]struct{})

	if agentMap, ok := h.subscriptions[agentID]; ok {
		if connMap, ok := agentMap[data.ProbeID]; ok {
			for connID := range connMap {
				recipients[connID] = struct{}{}
			}
		}
		if connMap, ok := agentMap[0]; ok {
			for connID := range connMap {
				recipients[connID] = struct{}{}
			}
		}
	}

	if len(recipients) == 0 {
		return
	}

	// data is a copy; the signed-in panels still get the full row.
	data.Payload = publicPayload(probe.Type(data.Type), data.Target, data.Payload)
	data.Target = publicURL(data.Target)
	payload, err := json.Marshal(map[string]interface{}{
		"event": "probe_data",
		"data":  data,
	})
	if err != nil {
		return
	}

	for connID := range recipients {
		if conn, ok := h.conns[connID]; ok {
			select {
			case conn.Send <- payload:
			default:
			}
		}
	}
}

// Read pump for raw WebSocket
func (c *RawShareConn) readPump(hub *RawShareHub) {
	defer func() {
		hub.Unregister(c.ID)
		c.Conn.Close()
		log.Infof("[RawShareWS] Connection %s closed", c.ID)
	}()

	c.Conn.SetReadLimit(4096)
	c.Conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	c.Conn.SetPongHandler(func(string) error {
		c.Conn.SetReadDeadline(time.Now().Add(60 * time.Second))
		return nil
	})

	for {
		_, message, err := c.Conn.ReadMessage()
		if err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseAbnormalClosure) {
				log.Warnf("[RawShareWS] Read error: %v", err)
			}
			break
		}

		var msg struct {
			Event string          `json:"event"`
			Data  json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(message, &msg); err != nil {
			continue
		}

		switch msg.Event {
		case "subscribe":
			var sub struct {
				ProbeID uint `json:"probe_id"`
			}
			if err := json.Unmarshal(msg.Data, &sub); err == nil {
				hub.Subscribe(c.ID, c.AgentID, sub.ProbeID)
				ack, _ := json.Marshal(map[string]interface{}{
					"event": "subscribe_ok",
					"data":  map[string]uint{"agent_id": c.AgentID, "probe_id": sub.ProbeID},
				})
				c.Send <- ack
			}
		case "ping":
			pong, _ := json.Marshal(map[string]string{"event": "pong"})
			c.Send <- pong
		}
	}
}

// Write pump for raw WebSocket
func (c *RawShareConn) writePump() {
	ticker := time.NewTicker(30 * time.Second)
	defer func() {
		ticker.Stop()
		c.Conn.Close()
	}()

	for {
		select {
		case message, ok := <-c.Send:
			c.Conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if !ok {
				c.Conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}
			if err := c.Conn.WriteMessage(websocket.TextMessage, message); err != nil {
				return
			}
		case <-ticker.C:
			c.Conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := c.Conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}
