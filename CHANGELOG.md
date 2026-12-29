# Changelog

## [2.1.1](https://github.com/roadrunner-server/pool/compare/v2.1.0...v2.1.1) (2026-12-29)


### Miscellaneous Chores

* **deps:** update events to v1.1.1 ([73206ed](https://github.com/roadrunner-server/pool/commit/73206ed1b8f6abf73bf8eed7b8d5c5830b6c7049))

## 2.1.0 (2026-12-09)

### 🎯 Core

- ✨ **Worker stderr logger**: Add `worker.WithStderrLog`, `pool.NewPoolAllocator` trailing `worker.Options`, and `static_pool.WithStderrLogger` to route worker standard error output separately from internal pool logs. Falls back to the main logger when unset or `nil`. See [PR #83](https://github.com/roadrunner-server/pool/pull/83) and [roadrunner#2423](https://github.com/roadrunner-server/roadrunner/issues/2423).
- 📦 **Dependencies**: Update `github.com/roadrunner-server/goridge/v4` to `v4.0.2`, `golang.org/x/sys` to `v0.51.0`, and the Go toolchain in `go.mod` to `go1.27.5`.

## 2.0.1 (2026-12-01)

### 🎯 Core

- ✨ **JSON v2**: Migrate control protocol JSON encoding and decoding to `encoding/json/v2`. The JSON decoder rejects duplicate member names in worker PID responses. See [PR #78](https://github.com/roadrunner-server/pool/pull/78).
- 📦 **Dependencies**: Update `github.com/roadrunner-server/goridge/v4` to `v4.0.1`, `github.com/roadrunner-server/errors` to `v1.6.0`, `github.com/roadrunner-server/events` to `v1.1.0`, `golang.org/x/sync` to `v0.25.0` ([PR #79](https://github.com/roadrunner-server/pool/pull/79)), and the Go toolchain in `go.mod` to `go1.27.4`.
