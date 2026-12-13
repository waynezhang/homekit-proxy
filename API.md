# HomeKit Proxy HTTP API

## Authentication

All `/s/*` endpoints require authentication. `HOMEKIT_PROXY_USER` and `HOMEKIT_PROXY_PASSWORD` must be set; the server refuses to start without them unless `HOMEKIT_PROXY_NO_AUTH=true` is set to disable authentication.

Sessions are kept in `sessions.db` in the database directory, so they survive restarts and updates. A session ends after 30 days without use (`HOMEKIT_PROXY_SESSION_DAYS`); each use extends it. Changing the username or password ends all sessions. After 5 failed logins a client is locked out for 1 minute, doubling with each further failure up to 1 hour; `/api/login` returns `429` while locked out.

Set `HOMEKIT_PROXY_AUTH_TOKEN` to a secret value and pass it as a bearer token:

```
Authorization: Bearer <HOMEKIT_PROXY_AUTH_TOKEN>
```

---

## Data

### `GET /s/all`
Returns all accessories and automations.

**Response:**
```json
{
  "now": "2026-03-28T00:00:00Z",
  "name": "bridge name",
  "characteristics": [
    {
      "id": 1,
      "name": "Living Room - on",
      "type": "on",
      "value": "true",
      "min": "",
      "max": "",
      "step": "",
      "area": "living room",
      "icon": ""
    }
  ],
  "automations": [
    {
      "id": 1,
      "name": "Morning Routine",
      "cmd": "/path/to/script.sh",
      "cron": "0 7 * * *",
      "tolerance": 0,
      "last_run": "2026-03-28T07:00:00Z",
      "last_error": "",
      "next_run": "2026-03-29T07:00:00Z",
      "enabled": true,
      "group": "morning"
    }
  ]
}
```
Note: `next_run` is zero-value when automation is disabled.

---

## Control

### `POST /s/c/{id}`
Updates a characteristic value. `{id}` is the integer characteristic ID from `/s/all`.

**Request:**
```json
{ "value": "true" }
```
Value is a string regardless of characteristic type (e.g. `"22.5"` for temperature, `"true"` for boolean).

**Response:**
```json
{ "result": "OK" }
```

---

### `POST /s/a/{id}`
Enables or disables an automation. The state is saved as `enabled` in `automation.yaml`, which then reloads the server like any other edit. Returns 404 for an unknown id.

**Request:**
```json
{ "value": "true" }
```
`value` must be parseable as a boolean (`"true"`, `"false"`, `"1"`, `"0"`).

**Response:**
```json
{ "result": "OK" }
```

---

### `POST /s/a/{id}/run`
Runs an automation's command immediately, whether or not it is enabled.

**Response:**
```json
{ "result": "OK" }
```

---

## Editing Automations

These endpoints edit `automation.yaml`. The server then reloads its configuration, as it does when the file is edited by hand, so the change takes effect about a second after the response. Comments in the file are kept.

The editable fields are:

| Field | Description |
|---|---|
| `name` | Required, single line, at most 100 characters. |
| `cron` | Required. A 5-field cron expression (`minute hour day month weekday`) or a descriptor such as `@daily` or `@every 90m`. English phrases such as `every 5 minutes` are rejected. |
| `cmd` | Required, at most 4096 characters. Run with `sh -c`. |
| `offset` | Random offset in seconds, `0`–`86400`: each run moves by a random amount up to this many seconds earlier or later. Shown as `tolerance` in `/s/all`. |
| `group` | Optional, single line, at most 100 characters. |

> Anyone who can call these endpoints can run any command on the host. Keep authentication enabled.

### `GET /s/cron?expr={schedule}`
Checks a schedule with the same parser the scheduler uses, without saving anything. Used by the editor's live preview.

**Response:**
```json
{ "valid": true, "next": ["2026-12-10T07:00:00+09:00", "2026-12-11T07:00:00+09:00", "2026-12-14T07:00:00+09:00"] }
```
```json
{ "valid": false, "error": "Expected 4 to 5 fields, found 6: 0 * * * * *" }
```

### `POST /s/a`
Creates an automation. Its id is one higher than the highest existing id. New automations start disabled.

**Request:**
```json
{ "name": "Night lights", "cron": "0 22 * * *", "cmd": "lights off", "offset": 30, "group": "Lights" }
```

**Response:**
```json
{ "result": "OK", "id": 6 }
```

### `POST /s/a/{id}/update`
Replaces the editable fields of an automation. The request body is the same as for create; all fields are written.

**Response:**
```json
{ "result": "OK" }
```

### `POST /s/a/{id}/delete`
Removes an automation from `automation.yaml`.

**Response:**
```json
{ "result": "OK" }
```

---

## Error Responses

| Status | Condition |
|---|---|
| `400` | Malformed body, invalid ID, non-boolean value, invalid automation field (the `error` field says which) |
| `401` | Missing or invalid bearer token (protected endpoints) |
| `404` | Automation not found (update, delete) |
| `405` | Wrong HTTP method |
| `500` | Command execution failure, DB error |
