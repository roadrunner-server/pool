# Changelog

## [2.1.0](https://github.com/roadrunner-server/pool/compare/v2.0.1...v2.1.0) (2026-12-09)


### Features

* **worker:** support dedicated stderr logger ([#83](https://github.com/roadrunner-server/pool/issues/83)) ([95991b1](https://github.com/roadrunner-server/pool/commit/95991b13b02366dcca210402987f792fbc0b1f18))

## 2.0.1 (2026-12-01)

### 🎯 Core

- ✨ **JSON v2**: Migrate control protocol JSON encoding and decoding to `encoding/json/v2`. The JSON decoder rejects duplicate member names in worker PID responses. See [PR #78](https://github.com/roadrunner-server/pool/pull/78).
- 📦 **Dependencies**: Update `github.com/roadrunner-server/goridge/v4` to `v4.0.1`, `github.com/roadrunner-server/errors` to `v1.6.0`, `github.com/roadrunner-server/events` to `v1.1.0`, `golang.org/x/sync` to `v0.25.0` ([PR #79](https://github.com/roadrunner-server/pool/pull/79)), and the Go toolchain in `go.mod` to `go1.27.4`.
