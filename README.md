# Hoenn Reading Coach

Hoenn Reading Coach is a Go web app for reading-comprehension practice with teacher/student workflows, class rosters, and assignment submissions.

This app uses:

- Go `net/http` routing and handlers
- GORM + SQLite for persistence
- Server-side templates via `html/template`
- Bootstrap 5 via CDN
- Clever OAuth (SSO) + district token sync for rostering

## Clever Integration (SSO + District Sync)

The app uses a hybrid Clever flow:

- **SSO bearer token** logs users in and maps Clever users to local `User` records.
- **District-app token** syncs full roster data (sections, teachers, students) into local tables.

### 1) Configure environment variables

```bash
export SESSION_KEY="replace-with-random-secret"
export CLEVER_CLIENT_ID="your-clever-client-id"
export CLEVER_CLIENT_SECRET="your-clever-client-secret"
export CLEVER_REDIRECT_URI="http://localhost:8080/auth/clever/callback"
export CLEVER_DISTRICT_TOKEN="your-district-app-token"
```

Notes:

- `CLEVER_REDIRECT_URI` is optional; the app defaults to `http://localhost:8080/auth/clever/callback`.
- `CLEVER_DISTRICT_TOKEN` is required for full roster sync.

### 2) Start the app

```bash
go run .
```

Then open [http://localhost:8080/login](http://localhost:8080/login).

### 3) Sign in with Clever

- Click **Sign in with Clever** on the login page.
- Complete OAuth in Clever.
- The callback maps/creates the local user using Clever profile fields.

### 4) Sync district roster data

After login (teacher/admin role), use:

- Dashboard button: **Sync Clever Roster**
- Endpoint: `POST /sync/clever`

Sync currently pulls from Clever endpoints:

- `GET /sections`
- `GET /sections/{id}/users?role=teacher`
- `GET /sections/{id}/users?role=student`
- `GET /sections/{id}/school`

### 5) Verify synced data with JSON endpoints

Use these authenticated endpoints:

- `GET /api/users`
- `GET /api/classes`

Example (after logging in through browser):

```bash
curl -s http://localhost:8080/api/users | jq
curl -s http://localhost:8080/api/classes | jq
```

If your `curl` session is unauthenticated, call the endpoints directly in your browser.

## Core Application Routes

- `GET /dashboard` - user dashboard (profile + Clever sync actions + section visibility)
- `GET /classes` - list classes for the signed-in user
- `GET /classes/{id}` - class roster + assignments
- `POST /classes/{id}/assignments/new` - teacher creates assignment
- `POST /assignments/{id}/submit` - student submits text/link work
- `POST /submissions/{id}/grade` - teacher stores grade

## Local Development

```bash
go fmt ./...
go test ./...
```

SQLite database file:

- `hoenn.db` (created automatically by GORM migrations)

