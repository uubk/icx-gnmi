# Changelog

## [2.2.0](https://github.com/uubk/icx-gnmi/compare/v2.1.2...v2.2.0) (2026-12-28)


### Features

* set a VLAN's IGMP snooping mode ([d1ce3b7](https://github.com/uubk/icx-gnmi/commit/d1ce3b7177903581be7a08318057234ab9eac095))


### Bug Fixes

* **deps:** build on gnxi-kit 2.7.1 ([74c61a2](https://github.com/uubk/icx-gnmi/commit/74c61a2767972ff195885dc1d51e249b8bf3a367))
* refuse an SNMP privacy password of more than 16 characters ([c805b74](https://github.com/uubk/icx-gnmi/commit/c805b747a5e5b25aa85887376821bcb0fa76dafa))
* refuse the VLANs FastIron reserves ([161b42c](https://github.com/uubk/icx-gnmi/commit/161b42c85c31e16722f99e13e864e29aa86296cf))
* take FastIron's broadcast-limit rounding note as a note ([721f3f7](https://github.com/uubk/icx-gnmi/commit/721f3f785d1679b78d7240b2360f468319f86087))

## [2.1.2](https://github.com/uubk/icx-gnmi/compare/v2.1.1...v2.1.2) (2026-12-27)


### Bug Fixes

* wait for the end of write memory on FastIron ([b91e1eb](https://github.com/uubk/icx-gnmi/commit/b91e1eb1f7370f7c0d7d7314849b6eead981963c))
* wait for the end of write memory on FastIron ([bc39cfe](https://github.com/uubk/icx-gnmi/commit/bc39cfee564c8297c7380361d06d26fca9cdb613))

## [2.1.1](https://github.com/uubk/icx-gnmi/compare/v2.1.0...v2.1.1) (2026-12-27)


### Bug Fixes

* offer diffie-hellman-group1-sha1 to FastIron switches ([c4af7fc](https://github.com/uubk/icx-gnmi/commit/c4af7fcd6c6ed97af0b17a1a02d4960a79b71a46))
* offer diffie-hellman-group1-sha1 to FastIron switches ([7238924](https://github.com/uubk/icx-gnmi/commit/72389240834790088e198d7e04bc28b50f21826e))

## [2.1.0](https://github.com/uubk/icx-gnmi/compare/v2.0.0...v2.1.0) (2026-12-24)


### ⚠ BREAKING CHANGES

* take the generation of the YANG modules and the build of the gateway's kind from gnxi-kit
* take the gateway, gNOI and gNSI from gnxi-kit
* take the device core from gnxi-kit
* take the poller and the session of the state areas from gnxi-kit
* take the gNMI server over the trees of the grammar from gnxi-kit
* take the grammar engine, the planner and the session from gnxi-kit

### Features

* Use shared code from kit ([30c1856](https://github.com/uubk/icx-gnmi/commit/30c185600902ddf2f4fdb6faaee409f0e95c7440))


### Miscellaneous Chores

* release 2.1.0 ([db326eb](https://github.com/uubk/icx-gnmi/commit/db326ebec4a8765439de0c365506551ce8eb3585))


### Code Refactoring

* take the device core from gnxi-kit ([4e78137](https://github.com/uubk/icx-gnmi/commit/4e78137bb67df34a4ae4555fc1c785d3ab3aab26))
* take the gateway, gNOI and gNSI from gnxi-kit ([39112bf](https://github.com/uubk/icx-gnmi/commit/39112bfeca3b8c65b13c45da977b4ca90606337e))
* take the generation of the YANG modules and the build of the gateway's kind from gnxi-kit ([8872f2d](https://github.com/uubk/icx-gnmi/commit/8872f2d817fedfb3815aeb2d8981466cde0dbdba))
* take the gNMI server over the trees of the grammar from gnxi-kit ([5699593](https://github.com/uubk/icx-gnmi/commit/56995932485b9ca14763b2e32cf7c3a47daf1427))
* take the grammar engine, the planner and the session from gnxi-kit ([573901f](https://github.com/uubk/icx-gnmi/commit/573901f4e1ed54ef464fdb5e022c5a01ee6584a1))
* take the poller and the session of the state areas from gnxi-kit ([4c58405](https://github.com/uubk/icx-gnmi/commit/4c584053005eb699fa8c6c89dfa71fc908e7cf35))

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
