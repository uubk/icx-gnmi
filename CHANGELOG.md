# Changelog

## [2.0.0](https://github.com/uubk/icx-gnmi/compare/v1.1.0...v2.0.0) (2026-12-18)


### ⚠ BREAKING CHANGES

* require TLS for gateway connections
* manage gateway targets through gNMI

### Features

* follow switch password changes after a fresh login ([c8967b6](https://github.com/uubk/icx-gnmi/commit/c8967b67f590ab4d6e71cfa69e6041dcd9bd8502))
* manage gateway targets through gNMI ([4f7f4df](https://github.com/uubk/icx-gnmi/commit/4f7f4df795b2439345ad86527661871c9a249710))
* require TLS for gateway connections ([620db8d](https://github.com/uubk/icx-gnmi/commit/620db8d73212fc0fafd13d11084b2787473de343))
* serve no target, and trust a switch's host key on first use ([6364d3a](https://github.com/uubk/icx-gnmi/commit/6364d3a6249a71124b002cbcd194ecd272c06320))
* Support starts with no targets ([41925ef](https://github.com/uubk/icx-gnmi/commit/41925ef15a38b443222967f0a686823bd4dffec5))


### Bug Fixes

* stopping before the gateway serves is no error ([c43c403](https://github.com/uubk/icx-gnmi/commit/c43c4031980d603d1207ac8ff312d57369d6240b))
* use the /v2 module path ([6808240](https://github.com/uubk/icx-gnmi/commit/68082406330ea9d765187f05c671af96354bc560))
* use the /v2 module path ([8d8d92d](https://github.com/uubk/icx-gnmi/commit/8d8d92db724635e0380b4f9d807d69877ae180a1))

## [1.1.0](https://github.com/uubk/icx-gnmi/compare/v1.0.0...v1.1.0) (2026-12-12)


### ⚠ BREAKING CHANGES

* conf.Digest and the YANG typedef hex-digest are removed; auth-key and priv-key of an SNMPv3 user are a password of 8 to 20 characters, a digest longer than that, or the mask, and a Set that states a digest is InvalidArgument.

### Features

* sFlow and local Ethernet mirroring in the configuration model ([d5ba2c3](https://github.com/uubk/icx-gnmi/commit/d5ba2c37e14010710507895068b81f3bfe3490f5))
* state SNMPv3 keys as passwords ([dc63031](https://github.com/uubk/icx-gnmi/commit/dc63031b1d53c7bc09530129451fe3b38a985103))
* the interface index of a port ([27e3a7f](https://github.com/uubk/icx-gnmi/commit/27e3a7f2b94c0359a93bed4dab58e4961ac27fd7))


### Bug Fixes

* accept client keepalive pings every 30 s ([fd69d97](https://github.com/uubk/icx-gnmi/commit/fd69d9739763300bda23957fc71d4f1314548933))
* **deps:** update gnxi-kit to v1.1.0 ([c52ebfc](https://github.com/uubk/icx-gnmi/commit/c52ebfc080fbd8e0df9f685feb09cfde6927f111))
* **deps:** update gnxi-kit to v1.1.0 ([626ef2b](https://github.com/uubk/icx-gnmi/commit/626ef2bb65c3c91d5565db74703541d39295f675))
* run Ping and Traceroute on a session of their own ([53f2fc8](https://github.com/uubk/icx-gnmi/commit/53f2fc8377bbbc5193ca7b099037be44e5cec98a))


### Miscellaneous Chores

* release 1.1.0 ([f34987e](https://github.com/uubk/icx-gnmi/commit/f34987ee00abde86107ec6648ff9e9e10360ad7e))

## 1.0.0 (2026-12-08)


### Features

* Initial import ([fe83c61](https://github.com/uubk/icx-gnmi/commit/fe83c61e2abcf2758948d40febdf511c1259f04a))
