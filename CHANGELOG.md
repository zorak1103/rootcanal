# Changelog

## [Unreleased]

### Added
- `ssh_accept_host_key` MCP tool: preview and re-trust a changed SSH host key after a server rebuild. Requires `allow_known_hosts_update: true` per-host. Two-step flow: preview returns both fingerprints; confirm (with `expected_fingerprint` echo) rewrites the known_hosts entry atomically. Closes #14.
- Per-host `allow_known_hosts_update` config field (default `false`). Enables `ssh_accept_host_key` for that host.
- Key-mismatch error from `ProdDialer` now includes a hint pointing to `ssh_accept_host_key` and `allow_known_hosts_update`.
- Mutation testing via `offby`, scoped to `./internal/...` and gated on lines changed vs `main` (`-diff` + `-threshold 100`). Runs as a CI job and in the `pre-push` hook; run `task mutate` for a full unscoped report or `task mutate:install` to install locally.

### Changed
- Bumped Go toolchain requirement to 1.27.5 (`go.mod`).
- Session PTYs now use `default_term` / per-host `term`. The default changes from `xterm-256color` to the documented `dumb`; set `term: xterm-256color` to keep the old value.
- `ssh_session_send`: all lines of a multi-line input now run in the current shell. Lines after a command that starts a nested shell (`sudo -i`, `su`, `bash`) are no longer passed to that shell; start and leave it with `raw: true` instead.
- A negative per-host `idle_timeout` is now rejected when the config is loaded.

### Fixed
- `ssh_session_open`: wait for the shell to print its complete ready marker rather than its echoed boot command, so the first `ssh_session_send` does not include boot output. Closes #117.
- `ssh_session_send`: commands ending in `;`, `&`, a comment or a here-document no longer block the session; they return their exit code. Closes #115.
- `default_clean_output`, per-host `clean_output` and per-host `idle_timeout` are now applied to sessions, and `ssh_host_capabilities` reports the effective values.
- `wait_idle_ms` is now limited to `max_send_timeout_ms`, with a warning when clamped.

---

## [2.0.0] — 2026-05-20

### Breaking changes

- `ssh_session_send`: `closed: bool` replaced by `closed_reason: string`
- `ssh_session_send`: empty-input now continues waiting for in-flight marker (not drain-idle); use `wait_idle_ms` for peek
- `TERM` defaults to `"dumb"` (was `"xterm-256color"`)
- Output is clean by default (echo/ANSI stripped); pass `raw: true` to opt out

### New tools

- `ssh_run_once` — one-shot SSH exec channel; returns stdout, stderr, exit_code. No PTY, no MOTD.
- `ssh_list_hosts` — list all configured hosts with non-sensitive metadata
- `ssh_host_capabilities` — SSH/SFTP capabilities and session limits for a specific host

### Improvements

- Exit codes available on every `ssh_session_send` result
- MOTD suppressed automatically on session open
- Long-running commands: `still_running: true` + empty-input continuation
- Timeout clamping reported via `warnings` field
- `closed_reason` distinguishes `"exit"` / `"lost"` / `"idle"` / `"max_age"` / `"shutdown"` / `"explicit"`
- Optional client-supplied session names on `ssh_session_open`
- `ssh_session_list` includes `name`, `last_exit_code`, `still_running` per session
