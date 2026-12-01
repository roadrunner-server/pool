# Changelog

## 2.0.1 (2026-12-01)

### 🎯 Core

- ✨ **JSON v2**: Migrate control protocol JSON encoding and decoding to `encoding/json/v2`. The JSON decoder rejects duplicate member names in worker PID responses. See [PR #78](https://github.com/roadrunner-server/pool/pull/78).
- 📦 **Dependencies**: Update `github.com/roadrunner-server/goridge/v4` to `v4.0.1`, `github.com/roadrunner-server/errors` to `v1.6.0`, `github.com/roadrunner-server/events` to `v1.1.0`, `golang.org/x/sync` to `v0.25.0` ([PR #79](https://github.com/roadrunner-server/pool/pull/79)), and the Go toolchain in `go.mod` to `go1.27.4`.
