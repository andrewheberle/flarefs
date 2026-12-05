# Changelog

## 0.1.0 (2026-12-05)


### Features

* **client:** check Windows Share modes against NTFS in CI ([f1d550f](https://github.com/andrewheberle/flarefs/commit/f1d550fcd23e578c32ab065b1a4a21fdc3cdfc13))
* **client:** export Prometheus metrics, opt in with --metrics-addr ([#141](https://github.com/andrewheberle/flarefs/issues/141)) ([68a528f](https://github.com/andrewheberle/flarefs/commit/68a528fa8bb7eeef56f3db1336c4e587254f41f7))
* **client:** mount a Volume on Windows with WinFsp ([#115](https://github.com/andrewheberle/flarefs/issues/115)) ([35f269e](https://github.com/andrewheberle/flarefs/commit/35f269e7b54a69475ae596dfe3f9d75f0686ebfc))
* **client:** mount a Volume read-only on Linux, with the metadata cache ([#94](https://github.com/andrewheberle/flarefs/issues/94)) ([b015c65](https://github.com/andrewheberle/flarefs/commit/b015c65c62e9d5b9f9257792acbb223db4f0d506))
* **client:** open a Session with the Volume, and reconnect after a drop ([#93](https://github.com/andrewheberle/flarefs/issues/93)) ([604c051](https://github.com/andrewheberle/flarefs/commit/604c0516d3dd1c06cb71e1b660d0ec7be4d8381f))
* **client:** open, create, rename and remove on Linux ([#96](https://github.com/andrewheberle/flarefs/issues/96)) ([4ada4b5](https://github.com/andrewheberle/flarefs/commit/4ada4b5b75a946089ba280113b840fbebbf5a2f8))
* **client:** open, delete and rename the Windows way in the volume layer ([#112](https://github.com/andrewheberle/flarefs/issues/112)) ([9692695](https://github.com/andrewheberle/flarefs/commit/9692695c69fa85185e9455a22a9b1bdecd52082f))
* **client:** read file content, with an on-disk chunk cache ([#95](https://github.com/andrewheberle/flarefs/issues/95)) ([6d8bfe6](https://github.com/andrewheberle/flarefs/commit/6d8bfe681f0df608427a555957bbfe387862ebe2))
* **client:** register Handles again after a reconnect ([#109](https://github.com/andrewheberle/flarefs/issues/109)) ([d95db52](https://github.com/andrewheberle/flarefs/commit/d95db52f91562253646582b2a314de610fc85c3b))
* **client:** scaffold the Go client, with its CI ([#92](https://github.com/andrewheberle/flarefs/issues/92)) ([70ceca7](https://github.com/andrewheberle/flarefs/commit/70ceca7d7c2806c0c0e6e3e6e124fef8662d8ebc))
* **client:** send Windows change notifications, on a fork of go-winfsp ([#153](https://github.com/andrewheberle/flarefs/issues/153)) ([66a7ea6](https://github.com/andrewheberle/flarefs/commit/66a7ea6023bbed5e1add2946e747e0bb65b7f298))
* **client:** trace file system calls with OpenTelemetry, opt in ([#139](https://github.com/andrewheberle/flarefs/issues/139)) ([d8906df](https://github.com/andrewheberle/flarefs/commit/d8906df624897c71fd4b954041ba7344f72dc7ef))
* **client:** write files through Working copies, with Commits and Conflicted copies ([#98](https://github.com/andrewheberle/flarefs/issues/98)) ([50b3502](https://github.com/andrewheberle/flarefs/commit/50b3502da31325b3970adcaba5f52cf3569c34c1))
* **proto:** carry the creation time with a Commit ([89c7ad5](https://github.com/andrewheberle/flarefs/commit/89c7ad56872483b176a0b1410f3d01785c8b135e))
* **server:** add classic and POSIX deletes and renames ([d2702c9](https://github.com/andrewheberle/flarefs/commit/d2702c9987b87ed146dd98d935d7d2e0f9c7e79f))
* **server:** add MissingChunks, Commit and GetExtents, with packed extent pages ([#78](https://github.com/andrewheberle/flarefs/issues/78)) ([b6bfa4d](https://github.com/andrewheberle/flarefs/commit/b6bfa4dfb47bc487f8dd62285ef0a7d26b891525))
* **server:** add the chunk endpoints, with the edge cache ([#77](https://github.com/andrewheberle/flarefs/issues/77)) ([9df77b0](https://github.com/andrewheberle/flarefs/commit/9df77b024c5fb2ee4b542a3186d671edb9e14b3d))
* **server:** add the namespace: Lookup, ReadDir, Open and SetInfo ([#69](https://github.com/andrewheberle/flarefs/issues/69)) ([5995250](https://github.com/andrewheberle/flarefs/commit/599525013390611ec606dbcd2fae0567cb567e09))
* **server:** push each change to the other Sessions ([#72](https://github.com/andrewheberle/flarefs/issues/72)) ([ada6752](https://github.com/andrewheberle/flarefs/commit/ada6752b7469cb9b877d7e745bb454a08ada7939))
* **server:** refuse classic opens and deletes that would change a read-only file ([d2702c9](https://github.com/andrewheberle/flarefs/commit/d2702c9987b87ed146dd98d935d7d2e0f9c7e79f))
* **server:** register Handles at Open and check Share modes across Sessions ([#70](https://github.com/andrewheberle/flarefs/issues/70)) ([080b393](https://github.com/andrewheberle/flarefs/commit/080b39384e15fc8b4d8b20a6b9584dcc8dc96002))
* **server:** scaffold the Worker, the Volume object and the proto schema ([#66](https://github.com/andrewheberle/flarefs/issues/66)) ([f84f3a6](https://github.com/andrewheberle/flarefs/commit/f84f3a6c1ab78982dbd7757738f920ed55c26b5b))
* **server:** start Sessions with Hello and end them when the WebSocket closes ([#68](https://github.com/andrewheberle/flarefs/issues/68)) ([6b436ea](https://github.com/andrewheberle/flarefs/commit/6b436ead584174188a48cb4079605177a7404977))


### Bug Fixes

* **client:** commit from a snapshot, so reads and writes go on during uploads ([#133](https://github.com/andrewheberle/flarefs/issues/133)) ([7327a93](https://github.com/andrewheberle/flarefs/commit/7327a9374e2f46c24ee0f84988d9661ddd67a644))
* **client:** commit through the Handle a reconnect registered ([a8b2678](https://github.com/andrewheberle/flarefs/commit/a8b2678b98232410672cfb3ab0e8a3aa016f3cb9))
* **client:** drop a file from the cache when a Linux close removes it ([3b271f0](https://github.com/andrewheberle/flarefs/commit/3b271f0220c4c403e2c70fefde5e0acb4b5dfb28))
* **client:** forget a file another Session marked once this Session's release removes it ([f1d550f](https://github.com/andrewheberle/flarefs/commit/f1d550fcd23e578c32ab065b1a4a21fdc3cdfc13))
* **client:** keep a last write time set on an open file on Linux ([89c7ad5](https://github.com/andrewheberle/flarefs/commit/89c7ad56872483b176a0b1410f3d01785c8b135e))
* **client:** refuse reading a file that's Delete pending on Linux ([3b271f0](https://github.com/andrewheberle/flarefs/commit/3b271f0220c4c403e2c70fefde5e0acb4b5dfb28))
* **client:** retry chunk transfers for as long as the Session waits ([a8b2678](https://github.com/andrewheberle/flarefs/commit/a8b2678b98232410672cfb3ab0e8a3aa016f3cb9))
* **client:** save changes left by a crash as a Recovered copy ([#103](https://github.com/andrewheberle/flarefs/issues/103)) ([322a3dd](https://github.com/andrewheberle/flarefs/commit/322a3ddbca572f1a2db1dbe80b80faee56f08c34))
* **deps:** update module github.com/plakarkorp/go-cdc-chunkers to v2 ([#102](https://github.com/andrewheberle/flarefs/issues/102)) ([ecc7eac](https://github.com/andrewheberle/flarefs/commit/ecc7eac68c8d6cef214288ceaa7e38abaa2d3de5))
* **deps:** update module github.com/prometheus/common to v0.74.0 ([#143](https://github.com/andrewheberle/flarefs/issues/143)) ([338db50](https://github.com/andrewheberle/flarefs/commit/338db50d0c20e8e3ae76f07e8f07d101e4f707e5))
* **deps:** update module golang.org/x/sys to v0.50.0 ([#97](https://github.com/andrewheberle/flarefs/issues/97)) ([f236bcd](https://github.com/andrewheberle/flarefs/commit/f236bcd6d6b4c11e40c37630b9d1e0aabe60185e))


### Performance Improvements

* **client:** cut chunks at a 256 KiB average ([#108](https://github.com/andrewheberle/flarefs/issues/108)) ([d5f5919](https://github.com/andrewheberle/flarefs/commit/d5f591918e12ba23d97aef6fe5cc23c70dddc067))
* **client:** hold times set on a file with changes for its Commit, and send times on a clean file without waiting ([89c7ad5](https://github.com/andrewheberle/flarefs/commit/89c7ad56872483b176a0b1410f3d01785c8b135e))
* **client:** release the Handle at Cleanup without waiting for the reply ([#149](https://github.com/andrewheberle/flarefs/issues/149)) ([234e1f8](https://github.com/andrewheberle/flarefs/commit/234e1f8257bbfc9b4d393faf7f07a717e37124f0))
* **client:** skip uploading chunks already seen in the Volume ([#151](https://github.com/andrewheberle/flarefs/issues/151)) ([f54dc33](https://github.com/andrewheberle/flarefs/commit/f54dc33fc7a0efec46a2d1e3b24050055ba4beb0))
