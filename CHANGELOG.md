# Changelog

## [0.7.3](https://github.com/rknightion/polylens2otel/compare/v0.7.2...v0.7.3) (2027-01-02)


### Bug Fixes

* **deps:** update module go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc to v1.48.0 [security] ([#589](https://github.com/rknightion/polylens2otel/issues/589)) ([414a8db](https://github.com/rknightion/polylens2otel/commit/414a8dbba2361b642879ac6baf2868f1cfa58ab3))
* **deps:** update OpenTelemetry modules for security advisories ([#587](https://github.com/rknightion/polylens2otel/issues/587)) ([b6e6c55](https://github.com/rknightion/polylens2otel/commit/b6e6c55f790824a5bd36c74ffac26e79e53a0a15))

## [0.7.2](https://github.com/rknightion/polylens2otel/compare/v0.7.1...v0.7.2) (2026-12-29)


### Bug Fixes

* align OTLP HTTP configuration checks with gRPC ([#569](https://github.com/rknightion/polylens2otel/issues/569)) ([071d9f0](https://github.com/rknightion/polylens2otel/commit/071d9f0bd0356fe3bab12843424ae546accfc7c4))
* scope collector panels and alert when the exporter falls silent ([#568](https://github.com/rknightion/polylens2otel/issues/568)) ([2b5d9c5](https://github.com/rknightion/polylens2otel/commit/2b5d9c5e554c4590d2081fc30c52fbd2794b4c76))

## [0.7.1](https://github.com/rknightion/polylens2otel/compare/v0.7.0...v0.7.1) (2026-12-28)


### Bug Fixes

* **telemetry:** align phone HTTP device identity ([#555](https://github.com/rknightion/polylens2otel/issues/555)) ([e20c9fa](https://github.com/rknightion/polylens2otel/commit/e20c9fa96fa03c6338201c6532380d81faaa011c))

## [0.7.0](https://github.com/rknightion/polylens2otel/compare/v0.6.4...v0.7.0) (2026-12-27)


### Features

* check configuration offline and honour log settings ([#515](https://github.com/rknightion/polylens2otel/issues/515)) ([2be9d1d](https://github.com/rknightion/polylens2otel/commit/2be9d1db9471592ffa568234eff834db141cc409))
* sign release checksums with a verification bundle ([#512](https://github.com/rknightion/polylens2otel/issues/512)) ([cc6c994](https://github.com/rknightion/polylens2otel/commit/cc6c994498bf7e66cb87c27a6f05910e5f71eaf3))


### Bug Fixes

* align telemetry configuration diagnostics ([#509](https://github.com/rknightion/polylens2otel/issues/509)) ([7a4b917](https://github.com/rknightion/polylens2otel/commit/7a4b917dde9f7fb7d5601e94eb9913892bac44d7))
* **calls,stream:** retain late-completing calls, zero cleared active call states, and align streamed device attributes ([#524](https://github.com/rknightion/polylens2otel/issues/524)) ([2f0be60](https://github.com/rknightion/polylens2otel/commit/2f0be6006facea746c036ac1a05749cf4639514d))
* **config:** validate profiling.pyroscope.endpoint scheme and host ([#541](https://github.com/rknightion/polylens2otel/issues/541)) ([1be998e](https://github.com/rknightion/polylens2otel/commit/1be998ec7e91b8c1e056d2f12d98d3e956615ba3))
* **deps:** update module go.opentelemetry.io/proto/otlp to v1.12.0 ([#502](https://github.com/rknightion/polylens2otel/issues/502)) ([f6007ab](https://github.com/rknightion/polylens2otel/commit/f6007ab3f431eabb6865e445b3313583a6dcf7d1))
* **deps:** update module google.golang.org/grpc to v1.86.0 ([#503](https://github.com/rknightion/polylens2otel/issues/503)) ([11a5539](https://github.com/rknightion/polylens2otel/commit/11a553903ef00a9b78659b54b4f0bf8f07dd8146))
* **lens:** require encrypted schemes for non-loopback Poly Lens endpoints ([#532](https://github.com/rknightion/polylens2otel/issues/532)) ([db6ddfd](https://github.com/rknightion/polylens2otel/commit/db6ddfd7f10fa84a68e3cc83a149bace79c9664f))
* **phone:** increment checkpoint persist error counter on watermark write failure ([#529](https://github.com/rknightion/polylens2otel/issues/529)) ([4ffe2c8](https://github.com/rknightion/polylens2otel/commit/4ffe2c8f9246b829d38c21c2eb6ee3cc3e22fe7c))
* **phone:** validate phone addresses before connecting ([#537](https://github.com/rknightion/polylens2otel/issues/537)) ([ed57285](https://github.com/rknightion/polylens2otel/commit/ed5728595531973e9a4d3e41f15fc1aff52f4cbb))
* refresh phone targets and bound concurrent probes ([#497](https://github.com/rknightion/polylens2otel/issues/497)) ([e855321](https://github.com/rknightion/polylens2otel/commit/e8553215f7e4b0a4426e6414271d0cc0c4c85786))
* **telemetry:** honour OTLP environment headers and TLS settings ([#495](https://github.com/rknightion/polylens2otel/issues/495)) ([02ac711](https://github.com/rknightion/polylens2otel/commit/02ac7112ba18b5c2b1e8d41f92088e2c740d10ce))


### Refactoring

* share checkpoint and retry logic and remove unused helpers ([#514](https://github.com/rknightion/polylens2otel/issues/514)) ([8c3f818](https://github.com/rknightion/polylens2otel/commit/8c3f818a6d39f2824b0d78cfe615a72f65476b04))

## [0.6.4](https://github.com/rknightion/polylens2otel/compare/v0.6.3...v0.6.4) (2026-12-24)


### Bug Fixes

* **lens:** normalise discovered tenant ids ([#487](https://github.com/rknightion/polylens2otel/issues/487)) ([0a39570](https://github.com/rknightion/polylens2otel/commit/0a39570bb7a82bb31220bfa114b94b582753cc9b))

## [0.6.3](https://github.com/rknightion/polylens2otel/compare/v0.6.2...v0.6.3) (2026-12-24)


### Bug Fixes

* **lens:** normalise discovered tenant IDs before device and CDR collection ([#482](https://github.com/rknightion/polylens2otel/issues/482)) ([eb86f5d](https://github.com/rknightion/polylens2otel/commit/eb86f5d6055f16c4ef1aa3f7127eaa3b8e4bc735))

## [0.6.2](https://github.com/rknightion/polylens2otel/compare/v0.6.1...v0.6.2) (2026-12-23)


### Bug Fixes

* **cdr:** attribute collector health to its tenant ([#461](https://github.com/rknightion/polylens2otel/issues/461)) ([49ae56c](https://github.com/rknightion/polylens2otel/commit/49ae56c56e59fa21f636ba7247e430a60798f23c))
* **config:** reject non-positive active Lens ticker periods ([#452](https://github.com/rknightion/polylens2otel/issues/452)) ([49e6b46](https://github.com/rknightion/polylens2otel/commit/49e6b46293502fe19a34184e14888ed02860719b))
* **lens:** stop traversal on repeated pagination cursors ([#469](https://github.com/rknightion/polylens2otel/issues/469)) ([1e3f7ed](https://github.com/rknightion/polylens2otel/commit/1e3f7ed07862cde23086467a801dd792189941dd))
* normalise configured Lens tenant IDs ([#474](https://github.com/rknightion/polylens2otel/issues/474)) ([9dc3b82](https://github.com/rknightion/polylens2otel/commit/9dc3b82f33e26f3b73cc835ec934caa48b662b26))
* **phone:** add packet deltas to cumulative counters ([#453](https://github.com/rknightion/polylens2otel/issues/453)) ([f48858a](https://github.com/rknightion/polylens2otel/commit/f48858aa2faa9ad62d4ca3eff6f3caeb20c420d5))
* **phone:** check call eligibility against the saved watermark ([#450](https://github.com/rknightion/polylens2otel/issues/450)) ([bb310c9](https://github.com/rknightion/polylens2otel/commit/bb310c95950a5c4bbd739baf242964ba0d8213c9))
* **phone:** continue polling after handset read failures ([#472](https://github.com/rknightion/polylens2otel/issues/472)) ([91639db](https://github.com/rknightion/polylens2otel/commit/91639db61b9ef0c78f4f850657f8771266bb57ea))
* **phone:** count non-fatal probe errors per collector ([#463](https://github.com/rknightion/polylens2otel/issues/463)) ([69e6faf](https://github.com/rknightion/polylens2otel/commit/69e6faf2a647e22789c622a287ff04be96677bb6))
* **phone:** honour and validate configured polling intervals ([#466](https://github.com/rknightion/polylens2otel/issues/466)) ([5e6ef13](https://github.com/rknightion/polylens2otel/commit/5e6ef1352b8b110b1392ffeb211e8d3e1719841d))


### Performance

* **lens:** deduplicate firmware lookups within each poll ([#459](https://github.com/rknightion/polylens2otel/issues/459)) ([d84a895](https://github.com/rknightion/polylens2otel/commit/d84a8958b15456f1eec8a721d50d0b37bbe3d215))


### Refactoring

* share atomic watermark file replacement ([#465](https://github.com/rknightion/polylens2otel/issues/465)) ([dc46800](https://github.com/rknightion/polylens2otel/commit/dc468009f6e3375890cfb1b5145a93b8f95a4aa3))

## [0.6.1](https://github.com/rknightion/polylens2otel/compare/v0.6.0...v0.6.1) (2026-12-23)


### Bug Fixes

* **dashboards:** use a label the metric has in the legend ([#446](https://github.com/rknightion/polylens2otel/issues/446)) ([1ba6eda](https://github.com/rknightion/polylens2otel/commit/1ba6eda80690656d9960c55abf4ba38386de4eb4))

## [0.6.0](https://github.com/rknightion/polylens2otel/compare/v0.5.0...v0.6.0) (2026-12-23)


### ⚠ BREAKING CHANGES

* use the shared exporter names from the Weaver registry ([#436](https://github.com/rknightion/polylens2otel/issues/436))

### Features

* use the shared exporter names from the Weaver registry ([#436](https://github.com/rknightion/polylens2otel/issues/436)) ([f848616](https://github.com/rknightion/polylens2otel/commit/f8486169916e23e5f2c848fa728151983a8c8c9f))

## [0.5.0](https://github.com/rknightion/polylens2otel/compare/v0.4.0...v0.5.0) (2026-12-21)


### ⚠ BREAKING CHANGES

* tighten HTTP redirect and OTLP transport handling ([#418](https://github.com/rknightion/polylens2otel/issues/418))

### Bug Fixes

* **deps:** build with Go 1.27.5 for GO-2026-7052/7051/7038 ([#350](https://github.com/rknightion/polylens2otel/issues/350)) ([3fd2565](https://github.com/rknightion/polylens2otel/commit/3fd2565682acc8df27dfa48a34e7605e4361f695))
* **deps:** update golangci-lint to v2.16.0 and escape the management endpoint path ([#334](https://github.com/rknightion/polylens2otel/issues/334)) ([aed3308](https://github.com/rknightion/polylens2otel/commit/aed33080add4a772c4d982f3213e35241168969c))
* **deps:** update module github.com/coder/websocket to v1.8.16 ([#318](https://github.com/rknightion/polylens2otel/issues/318)) ([ae3679a](https://github.com/rknightion/polylens2otel/commit/ae3679a1308472b434075f03828cb4e5c7cc975b))
* **deps:** update module github.com/coder/websocket to v1.8.17 ([#387](https://github.com/rknightion/polylens2otel/issues/387)) ([709fff2](https://github.com/rknightion/polylens2otel/commit/709fff2e72cc56ab1e550b5b264d08f0c89add1d))
* **deps:** update module github.com/go-viper/mapstructure/v2 to v2.6.0 ([#401](https://github.com/rknightion/polylens2otel/issues/401)) ([495c046](https://github.com/rknightion/polylens2otel/commit/495c046e4d2b0b1ebb0b212c5d8dda1c7c827e11))
* tighten HTTP redirect and OTLP transport handling ([#418](https://github.com/rknightion/polylens2otel/issues/418)) ([f8d4e4b](https://github.com/rknightion/polylens2otel/commit/f8d4e4bb9605bd50cad01fc6bbb89daa172aa50e))

## [0.4.0](https://github.com/rknightion/polylens2otel/compare/v0.3.0...v0.4.0) (2026-12-03)


### Features

* **otlp:** allow a plain OTLP endpoint without Grafana Cloud credentials ([#264](https://github.com/rknightion/polylens2otel/issues/264)) ([2dcc3a5](https://github.com/rknightion/polylens2otel/commit/2dcc3a5211b9eba61db5d0bbdfffae48ab8358b0))


### Bug Fixes

* **auto-rc:** grant actions: read to the publish caller ([8e25dcb](https://github.com/rknightion/polylens2otel/commit/8e25dcb7df22c690161a8c20917c9e5d342b6dd4))
* **ci:** repin rknightion/.github refs to v1.9.7 so Renovate can track them ([3d7591b](https://github.com/rknightion/polylens2otel/commit/3d7591b475eb46b78b8dda06a94c47f0d8c06c7a))
* **ci:** use the shared ghcr-cleanup reusable instead of a permanent dry run ([48ba907](https://github.com/rknightion/polylens2otel/commit/48ba9073d9286f7b5b75244ad37c71186efa978a))
* **ci:** verify the exact deployed revision ([#177](https://github.com/rknightion/polylens2otel/issues/177)) ([45eaf12](https://github.com/rknightion/polylens2otel/commit/45eaf127b382cce843b55782bb7b16b23ddf32cd))
* **ci:** verify the running build variant ([#179](https://github.com/rknightion/polylens2otel/issues/179)) ([e137b60](https://github.com/rknightion/polylens2otel/commit/e137b6036796ac647fbd624d9e09570688f06a48))
* declare docs social card ([c65b757](https://github.com/rknightion/polylens2otel/commit/c65b757712c5d5010502575f1cd5817744ae07ac))
* **deploy:** recognise the reviewed Edge publisher pin ([#289](https://github.com/rknightion/polylens2otel/issues/289)) ([15d113e](https://github.com/rknightion/polylens2otel/commit/15d113ef6663558562f8c63d9dbd96531c0271a2))
* **deps:** build with Go 1.27.4 ([#168](https://github.com/rknightion/polylens2otel/issues/168)) ([0b449c2](https://github.com/rknightion/polylens2otel/commit/0b449c2e70bd279302b25e63617cf9cbaa5c633b))
* **deps:** patch Go, network dependencies and runtime CA trust ([f4c7e43](https://github.com/rknightion/polylens2otel/commit/f4c7e437d74a34a4e7d7d884a12e4d2b7023e50a))
* **deps:** patch x/net for image publishing ([#174](https://github.com/rknightion/polylens2otel/issues/174)) ([7997ff7](https://github.com/rknightion/polylens2otel/commit/7997ff791b0bb6e128bf170bd339cbc38767a7ae))
* **deps:** update module github.com/grafana/pyroscope-go to v1.4.3 ([#119](https://github.com/rknightion/polylens2otel/issues/119)) ([f2f0fbb](https://github.com/rknightion/polylens2otel/commit/f2f0fbb4b1ce0198f7a88062b6a84d3f34e14074))
* **deps:** update module github.com/grafana/pyroscope-go to v1.5.0 ([#192](https://github.com/rknightion/polylens2otel/issues/192)) ([31fec61](https://github.com/rknightion/polylens2otel/commit/31fec61605544c4891f4528407bac3e6347b7f7c))
* **deps:** update module github.com/knadh/koanf/providers/env/v2 to v2.0.2 ([#124](https://github.com/rknightion/polylens2otel/issues/124)) ([9843357](https://github.com/rknightion/polylens2otel/commit/9843357d4d38c7dd0c96d861284e172f1df3a9fa))
* **deps:** update module github.com/knadh/koanf/v2 to v2.3.7 ([#113](https://github.com/rknightion/polylens2otel/issues/113)) ([b4ba0b8](https://github.com/rknightion/polylens2otel/commit/b4ba0b87a1c221296a1e92a8371864f3f5243e76))
* **deps:** update module github.com/knadh/koanf/v2 to v2.3.8 ([#129](https://github.com/rknightion/polylens2otel/issues/129)) ([c6538ec](https://github.com/rknightion/polylens2otel/commit/c6538ec04c9326e3208ec41360728be9498cb5bb))
* **deps:** update module github.com/knadh/koanf/v2 to v2.4.1 ([#155](https://github.com/rknightion/polylens2otel/issues/155)) ([51393cd](https://github.com/rknightion/polylens2otel/commit/51393cd550de19d127336e6060c0f0cd49d49860))
* **deps:** update opentelemetry to v1 ([#120](https://github.com/rknightion/polylens2otel/issues/120)) ([676637a](https://github.com/rknightion/polylens2otel/commit/676637a1a2ead015a79842530ee108aab559c2dd))
* **grafana-sync:** repoint the git add pathspec at grafana/ too ([eea1f75](https://github.com/rknightion/polylens2otel/commit/eea1f755c135a7f575adfbc05abb4ca855b46ee1))
* **grafana-sync:** write into the hub's grafana/ subtree ([e6f9b27](https://github.com/rknightion/polylens2otel/commit/e6f9b27478aebbb32ebfc095b81ec57236ccb6da))

## [0.3.0](https://github.com/rknightion/polylens2otel/compare/v0.2.0...v0.3.0) (2026-08-13)


### Features

* **config:** support phone-only startup without Lens ([ad36b32](https://github.com/rknightion/polylens2otel/commit/ad36b320f56167c88c11a8f0826e3c303b33f3da)), closes [#51](https://github.com/rknightion/polylens2otel/issues/51)
* **grafana:** add comprehensive v2 dashboard ([666a77a](https://github.com/rknightion/polylens2otel/commit/666a77a5687488bfbccd903f8d5a60be3cf9fd4e))
* **phone:** default to Lens policy authentication ([33c448b](https://github.com/rknightion/polylens2otel/commit/33c448b3afba5f4ba0a83167b7d474452ae89218)), closes [#51](https://github.com/rknightion/polylens2otel/issues/51) [#55](https://github.com/rknightion/polylens2otel/issues/55)
* **phone:** emit call and network telemetry ([bfc090f](https://github.com/rknightion/polylens2otel/commit/bfc090febd7a6ca4c41d6bd445636bd531ac95ac)), closes [#57](https://github.com/rknightion/polylens2otel/issues/57) [#58](https://github.com/rknightion/polylens2otel/issues/58)


### Bug Fixes

* **ci:** call GHCR pagination correctly ([7642e48](https://github.com/rknightion/polylens2otel/commit/7642e483e5ab7f5cb6aef3572da53e6a90fbdae7)), closes [#49](https://github.com/rknightion/polylens2otel/issues/49)
* **ci:** consume verified actionlint installer ([9c3bce4](https://github.com/rknightion/polylens2otel/commit/9c3bce4c305b9326c112fcd01e3157c46b67e7c5)), closes [#53](https://github.com/rknightion/polylens2otel/issues/53)
* **ci:** pin release installer versions ([b5e4225](https://github.com/rknightion/polylens2otel/commit/b5e42254a4583807ee45154b7b3c7d08966d14ba)), closes [#48](https://github.com/rknightion/polylens2otel/issues/48)
* **config:** document collector intervals ([af6fd5d](https://github.com/rknightion/polylens2otel/commit/af6fd5d3afc376a30fdbcf8a0333ab2fb0baa313)), closes [#61](https://github.com/rknightion/polylens2otel/issues/61)
* **grafana:** correct live dashboard queries ([d7f7208](https://github.com/rknightion/polylens2otel/commit/d7f7208914762f5ff822b7ed85e920df84f627f5)), closes [#67](https://github.com/rknightion/polylens2otel/issues/67)
* **grafana:** keep healthy uptime green ([ca10d89](https://github.com/rknightion/polylens2otel/commit/ca10d893678b1e581ad8a67cdc72426bf38c52c2)), closes [#67](https://github.com/rknightion/polylens2otel/issues/67)
* **grafana:** render collector traces and CDR rates ([823443c](https://github.com/rknightion/polylens2otel/commit/823443cc0466bb58e5bc9e2a095413ccd13e6786)), closes [#67](https://github.com/rknightion/polylens2otel/issues/67)
* **phone:** apply phone timezone to call logs ([8dd886d](https://github.com/rknightion/polylens2otel/commit/8dd886d24dc4ab5b07b8c3191a52af0fa002f056)), closes [#65](https://github.com/rknightion/polylens2otel/issues/65)
* **phone:** migrate call-log watermarks ([6539c7b](https://github.com/rknightion/polylens2otel/commit/6539c7bb0e76c46c6b3109bf6befb6203e55b183)), closes [#65](https://github.com/rknightion/polylens2otel/issues/65)
* **release:** verify Syft downloads ([902bf45](https://github.com/rknightion/polylens2otel/commit/902bf450a8f33b6dcd2b373d61567faf0a85c70d)), closes [#48](https://github.com/rknightion/polylens2otel/issues/48)
* **stream:** treat cancellation as clean shutdown ([f2f6882](https://github.com/rknightion/polylens2otel/commit/f2f6882cb9e5014d6c380f5d6bc4ecee3cd26faf)), closes [#56](https://github.com/rknightion/polylens2otel/issues/56)

## [0.2.0](https://github.com/rknightion/polylens2otel/compare/v0.1.0...v0.2.0) (2026-08-12)


### Features

* **phone:** resolve credentials from Lens policy ([d660a90](https://github.com/rknightion/polylens2otel/commit/d660a9092b6bc4ad9bb4ff11f9263da70f9a3d4a)), closes [#41](https://github.com/rknightion/polylens2otel/issues/41)


### Bug Fixes

* **release:** install Syft for binary SBOMs ([e98a182](https://github.com/rknightion/polylens2otel/commit/e98a1820c7caee7acc3a9d749ffc7abb81b24a71))
* **release:** resolve metadata from release tag ([25c6f22](https://github.com/rknightion/polylens2otel/commit/25c6f22b1a41e67c3eb4f235a5a4d681cee7bbee))

## 0.1.0 (2026-08-12)


### Features

* **cdr:** add checkpointed log collector ([43d766c](https://github.com/rknightion/polylens2otel/commit/43d766c86f76cd0f2239d17572ebbe0c8b67ddf9)), closes [#10](https://github.com/rknightion/polylens2otel/issues/10)
* **deploy:** add container and Helm packaging ([cf255d8](https://github.com/rknightion/polylens2otel/commit/cf255d8450b8db4c7121aa4e77b1e7351693a297)), closes [#6](https://github.com/rknightion/polylens2otel/issues/6)
* **grafana:** generate dashboards and alerts ([527a82c](https://github.com/rknightion/polylens2otel/commit/527a82ccd15414343fabadc2c3451ffe3efb393d)), closes [#14](https://github.com/rknightion/polylens2otel/issues/14)
* **lens:** add polling collectors ([66de137](https://github.com/rknightion/polylens2otel/commit/66de137699f850db634bdb0cb397ecbd26dc3b15)), closes [#8](https://github.com/rknightion/polylens2otel/issues/8)
* **lens:** add read-only GraphQL client ([09d87dd](https://github.com/rknightion/polylens2otel/commit/09d87dd4366cc9e550c9c9bd9b1146fc33c6b322)), closes [#3](https://github.com/rknightion/polylens2otel/issues/3)
* **phone:** add fleet-state collectors ([0f11d4d](https://github.com/rknightion/polylens2otel/commit/0f11d4d51d4db71827b27f4f7e3d4d57d7008a2b)), closes [#11](https://github.com/rknightion/polylens2otel/issues/11)
* **phone:** add identity-checked REST client ([f359e28](https://github.com/rknightion/polylens2otel/commit/f359e282fd0288474344d620a7c5a68fdbf1dc57)), closes [#4](https://github.com/rknightion/polylens2otel/issues/4)
* **phone:** add safe target resolution ([6ee257c](https://github.com/rknightion/polylens2otel/commit/6ee257c5d0a0fb042c9a7bcabf122355ba6f8a06)), closes [#12](https://github.com/rknightion/polylens2otel/issues/12)
* **runtime:** wire exporter integration ([b2fb09d](https://github.com/rknightion/polylens2otel/commit/b2fb09dfb5fe52bc6148fb806d4e51265981c8ba)), closes [#16](https://github.com/rknightion/polylens2otel/issues/16)
* **scaffold:** freeze exporter seams ([ffe7235](https://github.com/rknightion/polylens2otel/commit/ffe723526d34b1f5011e14f7281b509962bf1937)), closes [#2](https://github.com/rknightion/polylens2otel/issues/2)
* **selfobs:** add runtime instrumentation ([400b415](https://github.com/rknightion/polylens2otel/commit/400b4153c26ad4d350e3980a3109ff6f027d4f2a)), closes [#13](https://github.com/rknightion/polylens2otel/issues/13)
* **stream:** add named Lens subscription ([cf432ff](https://github.com/rknightion/polylens2otel/commit/cf432ff7e1a8f05494ec3008d9950fa8c4768705)), closes [#9](https://github.com/rknightion/polylens2otel/issues/9)


### Bug Fixes

* **build:** embed source metadata in images ([c1d9358](https://github.com/rknightion/polylens2otel/commit/c1d9358ff811bac3a2d933dff7be47e2a817cfd5)), closes [#34](https://github.com/rknightion/polylens2otel/issues/34)
* **ci:** close private workflow gaps ([afe18e7](https://github.com/rknightion/polylens2otel/commit/afe18e75a45b8e19c9147ca2d0658e8f23b30673)), closes [#5](https://github.com/rknightion/polylens2otel/issues/5)
* **ci:** make first-run gates phase-aware ([1740852](https://github.com/rknightion/polylens2otel/commit/17408523bf9e5bfa12114c2bcf4175a5b208fc93)), closes [#5](https://github.com/rknightion/polylens2otel/issues/5) [#6](https://github.com/rknightion/polylens2otel/issues/6)
* **ci:** support private first-run gates ([796485a](https://github.com/rknightion/polylens2otel/commit/796485ac79d127cbaaa302c1b492828416ea93d2)), closes [#5](https://github.com/rknightion/polylens2otel/issues/5)
* **deps:** update module github.com/coder/websocket to v1.8.15 ([#18](https://github.com/rknightion/polylens2otel/issues/18)) ([7e974b2](https://github.com/rknightion/polylens2otel/commit/7e974b2eb6f8f9583d9db8f1f22e10fdec4cbdc3))
* **deps:** update module github.com/grafana/pyroscope-go to v1.4.2 ([#19](https://github.com/rknightion/polylens2otel/issues/19)) ([78b9bcd](https://github.com/rknightion/polylens2otel/commit/78b9bcdc440a6745661020cee2d331342287594b))
* **hygiene:** distinguish source canaries from secrets ([fb6b411](https://github.com/rknightion/polylens2otel/commit/fb6b4116e3f8cb858690be266838f3eb44aa4678)), closes [#2](https://github.com/rknightion/polylens2otel/issues/2)
* **hygiene:** use documentation addresses in tests ([b5b5c9b](https://github.com/rknightion/polylens2otel/commit/b5b5c9b0205e70969d2b7cf07491e2db5060fc3b))
* **lens:** match live GraphQL variable types ([b81e8a6](https://github.com/rknightion/polylens2otel/commit/b81e8a6cd8fee6a920603073ada463b31d8a7e2c)), closes [#17](https://github.com/rknightion/polylens2otel/issues/17)
* **release:** force first release to v0.1.0 ([345fd53](https://github.com/rknightion/polylens2otel/commit/345fd5369b94827162bb6198f9ba237d1d52bec6))
* **release:** target initial v0.1.0 ([768be49](https://github.com/rknightion/polylens2otel/commit/768be49efc0dbee0f7965146cfe566ad0dd50981)), closes [#36](https://github.com/rknightion/polylens2otel/issues/36)
* **telemetry:** correct device series identity ([418edbe](https://github.com/rknightion/polylens2otel/commit/418edbe9d2ae99e515a7c693bbb803c7e2604cb0)), closes [#33](https://github.com/rknightion/polylens2otel/issues/33)

## Changelog

All notable changes to polylens2otel will be documented here.
