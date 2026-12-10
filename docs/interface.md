# Replacearr external interface

Replacearr is a long-running HTTP server. It has no subcommands. Configuration is environment variables, documented in the [README](../README.md#environment-variables). The process listens on `REPLACEARR_HOST`:`REPLACEARR_PORT` (default `0.0.0.0:8989`) and serves the web UI plus the APIs below.

JSON request and response bodies use camelCase. Errors are JSON objects with an `error` string and a non-2xx status.

## Authentication

| Input | Header or field | Result |
| :--- | :--- | :--- |
| Login | `POST /api/v1/auth/login` with `username`, `password`, optional `rememberMe` | `token`, `user`, and an `HttpOnly` `replacearr_token` cookie |
| Session | `Authorization: Bearer <jwt>` or the `replacearr_token` cookie | Authenticated user |
| API key | `X-Api-Key: <key>` or `?apikey=` | Scoped key (`all`, `sonarr`, `radarr`, `lidarr`, `readarr`, or `prowlarr`) |

`GET /api/v1/system/health` does not require authentication. Other `/api/v1` routes require a permission such as `tv:read` or `system:manage`.

## Native API (`/api/v1`)

Routes are registered in `internal/api/native` and `internal/auth`. The groups below are the supported surface.

| Area | Methods and paths |
| :--- | :--- |
| Session | `POST /auth/login`, `POST /auth/logout`, `GET /auth/me`, `GET /auth/sessions`, `DELETE /auth/sessions/{id}`, `POST /auth/sessions/revoke-others` |
| Users and keys | `GET/POST /users`, `PUT/DELETE /users/{id}`, `GET/POST /roles`, `PUT /roles/{id}`, `GET/POST /apikeys`, `DELETE /apikeys/{id}`, `GET /permissions` |
| Overview | `GET /overview` |
| TV | `GET/POST /series`, `DELETE /series/{id}`, `GET /series/lookup`, `GET /episodes`, episode subtitle routes under `/episodes/{id}/subtitles` |
| Movies | `GET/POST /movies`, `GET /movies/lookup`, `GET/PUT/DELETE /movies/{id}`, `POST /movies/{id}/refresh`, file and subtitle routes under `/movies/{id}` |
| Music | `GET/POST /artists`, `DELETE /artists/{id}`, `GET /artists/lookup`, `GET /albums`, `GET /tracks` |
| Books | `GET/POST /authors`, `DELETE /authors/{id}`, `GET /authors/lookup`, `GET/POST /books`, `DELETE /books/{id}`, `GET /books/lookup`, `GET /editions` |
| Indexers | `GET/POST /indexers`, `PUT/DELETE /indexers/{id}`, `POST /indexers/test`, `GET /indexers/definitions`, `GET /search` |
| Releases | `POST /releases/grab`, `POST /releases/manual` |
| Downloads | `GET /queue`, `DELETE /queue/{id}`, `GET/POST /downloadclients`, `PUT/DELETE /downloadclients/{id}`, `POST /downloadclients/test`, `POST /downloadclients/discover` |
| Profiles and folders | `GET/POST /profiles`, `PUT/DELETE /profiles/{id}`, `GET /qualities`, `GET/POST /rootfolders`, `DELETE /rootfolders/{id}`, `GET /subtitleprofiles`, `PUT /subtitleprofiles/{id}` |
| Activity | `GET /calendar`, `GET /history`, `GET /statistics`, `GET/POST /blocklist`, `DELETE /blocklist/{id}`, `DELETE /blocklist/bulk` |
| Library import | `POST /libraryimport/scan`, `GET /libraryimport/scan/{scanId}`, `POST /libraryimport`, `POST /libraryimport/rescan` |
| Settings | `GET/PUT /config`, `POST /config/apikey`, `GET/POST /tags`, `GET/DELETE /tags/{id}` |
| Plugins | `GET /plugins`, `PUT /plugins/{id}`, `POST /plugins/reload`, `POST /plugins/{id}/test`, catalog routes under `/plugins/catalog` |
| System | `GET /system/health`, `GET /system/healthchecks`, `GET /system/tasks`, `POST /system/tasks/{name}/run`, backup routes under `/system/backup`, `GET /system/updates`, `GET /system/logs`, `GET /system/changelog` |
| Covers and events | `GET /mediacover/{mediaType}/{id}/{name}`, `GET /notifications/stream` (SSE), `POST /webhooks/{pluginId}` |

`GET /overview` returns library counts, version, uptime, and compatibility base paths. List endpoints return JSON arrays of the resource. Create endpoints return the created object. Successful deletes return `204` or `{"status":"deleted"}`.

## Compatibility APIs

These prefixes speak the upstream *arr JSON so existing clients keep working. Wire details live in `docs/discovery/`.

| Client | Prefix | Also mounted at |
| :--- | :--- | :--- |
| Sonarr v3 | `/sonarr/api/v3` | `/api/v3` |
| Radarr v3 | `/radarr/api/v3` | `/api/v3` |
| Prowlarr v1 | `/prowlarr/api/v1` | `/api/v1` |
| Torznab | `/prowlarr/1/api?t=caps\|search\|tvsearch\|movie` | |
| Lidarr / Readarr | `/lidarr/api/v1`, `/readarr/api/v1` | Migration only |

Prowlarr Torznab query parameters are `t` (`caps`, `search`, `tvsearch`, `movie`), `q`, `season`, `ep`, and `apikey`. Responses are RSS/XML for search and the caps XML document for `t=caps`.

## Plugin SDK

Out-of-process plugins speak JSON-RPC 2.0 over stdin/stdout. The Go types are in [`pkg/pluginsdk`](../pkg/pluginsdk). The host scans `$REPLACEARR_CONFIG_DIR/plugins`. Marketplace installs are described in the README.
