# Site Administration

NetWatcher includes a site-wide administration panel for managing users, workspaces, and monitoring system health.

## Site Admin vs Workspace Admin

NetWatcher has two levels of administration:

| Level | Scope | Role Field |
|-------|-------|------------|
| **Site Admin** | System-wide access to all resources | `User.role = "SITE_ADMIN"` |
| **Workspace Admin** | Per-workspace management | `Member.role = "ADMIN"` or `"OWNER"` |

A user can be **both** a site admin AND have various workspace membership roles. Site admins can access the `/admin` panel and manage all resources regardless of workspace membership.

## Default Admin Bootstrap

On first deployment with an empty database, a default admin can be created automatically:

### Environment Variables

| Variable | Default | Description |
|----------|---------|-------------|
| `DEFAULT_ADMIN_EMAIL` | `admin@netwatcher.local` | Email for default admin |
| `DEFAULT_ADMIN_PASSWORD` | *(none)* | Password for default admin |

If `DEFAULT_ADMIN_PASSWORD` is set and no users exist, the controller creates a verified site admin on startup.

### Example

```bash
# docker-compose.yml
services:
  controller:
    environment:
      DEFAULT_ADMIN_EMAIL: admin@mycompany.com
      DEFAULT_ADMIN_PASSWORD: ${ADMIN_INITIAL_PASSWORD}
```

## Admin Panel

Access the admin panel at `/admin` (requires SITE_ADMIN role).

Every section is linked from the bar at the top. Searches, filters and pages are kept in the URL, so a view can be bookmarked or shared.

### Overview (`/admin`)
- Agents online, offline and never connected; workspaces; users
- Workspaces with agents down, most affected first
- Agent versions in use, linked to the matching agents

### Users (`/admin/users`)
- Search by name or email; filter by role and status (verified, unverified, invited)
- Edit name, email and verified status; send a password reset
- Grant or remove site admin
- Delete a user. This also ends their sessions and memberships. A user who still owns workspaces can't be deleted until those are transferred or deleted.

### Workspaces (`/admin/workspaces`)
- Search by name, description or owner email
- Edit or delete a workspace (deleting asks for its name)
- Open one to add, remove or change members, transfer ownership and see its agents

### Agents (`/admin/agents`)
- Search by name, workspace, location or ID; filter by status and version

### Global Agents (`/admin/global-agents`)
- Share an agent with every workspace, or stop sharing it
- See how many probes in other workspaces target it
- Choose whether new probes to it are two-way by default

### Voice Thresholds (`/admin/voice-thresholds`)
- Site-wide limits for voice-quality findings. Workspaces can still set their own.
- MOS grade cutoffs set the excellent, good, fair and poor grades in voice reports. The congestion limits mark moderate congestion; mild and severe scale with them.

### Connections (`/admin/system`)
- Agents with a live WebSocket, grouped by workspace or IP address

## API Endpoints

All endpoints require authentication with a `SITE_ADMIN` role user.

### Stats

| Method | Endpoint | Description |
|--------|----------|-------------|
| `GET` | `/admin/stats` | System-wide statistics |
| `GET` | `/admin/workspace-stats` | Per-workspace breakdown |

### Users

| Method | Endpoint | Description |
|--------|----------|-------------|
| `GET` | `/admin/users` | List users (`limit`, `offset`, `q`, `role`, `status`) |
| `GET` | `/admin/users/:id` | Get user details |
| `PUT` | `/admin/users/:id` | Update user |
| `DELETE` | `/admin/users/:id` | Delete user |
| `PUT` | `/admin/users/:id/role` | Set user role (USER or SITE_ADMIN) |

### Workspaces

| Method | Endpoint | Description |
|--------|----------|-------------|
| `GET` | `/admin/workspaces` | List workspaces with owner and counts (`limit`, `offset`, `q`) |
| `GET` | `/admin/workspaces/:id` | Get workspace with members/agents |
| `PUT` | `/admin/workspaces/:id` | Update workspace |
| `DELETE` | `/admin/workspaces/:id` | Delete workspace |
| `POST` | `/admin/workspaces/:id/transfer-ownership` | Make `user_id` the owner; the previous owner becomes an admin |

### Workspace Members

| Method | Endpoint | Description |
|--------|----------|-------------|
| `GET` | `/admin/workspaces/:id/members` | List members |
| `POST` | `/admin/workspaces/:id/members` | Add an existing user, or email an invite |
| `PUT` | `/admin/workspaces/:wID/members/:mID` | Update member role |
| `DELETE` | `/admin/workspaces/:wID/members/:mID` | Remove member |

### Agents

| Method | Endpoint | Description |
|--------|----------|-------------|
| `GET` | `/admin/agents` | List all agents (`limit`, `offset`, `q`, `status`, `version`, `workspace_id`) |
| `GET` | `/admin/agents/stats` | Agent statistics per workspace |

## Security Considerations

1. **Self-protection**: Admins cannot demote themselves or delete their own account
2. **Role validation**: Only `USER` and `SITE_ADMIN` roles are accepted via the API
3. **JWT verification**: All admin endpoints verify the user's role on every request
4. **Audit logging**: The controller logs every successful admin change (`[admin] change applied`) with the admin's ID, method and path

## Promoting a User to Site Admin

### Via API

```bash
curl -X PUT http://localhost:8080/admin/users/123/role \
  -H "Authorization: Bearer $ADMIN_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"role": "SITE_ADMIN"}'
```

### Via Admin Panel

1. Navigate to `/admin/users`
2. Find the user in the table
3. Click the shield icon to toggle admin status

## Troubleshooting

### "Access Denied" on /admin

Verify your user has `role = "SITE_ADMIN"`:

```sql
-- PostgreSQL
SELECT id, email, role FROM users WHERE email = 'you@example.com';

-- To promote manually:
UPDATE users SET role = 'SITE_ADMIN' WHERE email = 'you@example.com';
```

### Default Admin Not Created

Check controller logs for bootstrap messages:

```bash
docker compose logs controller | grep -i admin
```

Ensure:
- Database has no existing users
- `DEFAULT_ADMIN_PASSWORD` is set
