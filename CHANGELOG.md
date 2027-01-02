# Changelog

## [0.11.3](https://github.com/andrewheberle/flarefs/compare/v0.11.2...v0.11.3) (2027-01-02)


### Bug Fixes

* **client:** carry on, move on or stop a prefetch when it should ([#1076](https://github.com/andrewheberle/flarefs/issues/1076)) ([d1b7ccc](https://github.com/andrewheberle/flarefs/commit/d1b7cccefdbe5da7bf0faef4deb0e91e3514a296))
* **client:** give up after 30 seconds on a bucket that never answers ([#1049](https://github.com/andrewheberle/flarefs/issues/1049)) ([73cf744](https://github.com/andrewheberle/flarefs/commit/73cf744f690d7f120d23278f8923c24688b93f94))
* **client:** keep counting cached chunks whose files can't be deleted ([#1048](https://github.com/andrewheberle/flarefs/issues/1048)) ([b529403](https://github.com/andrewheberle/flarefs/commit/b52940326345eddacc8d697a4e1b1ed9295eecfa))
* **client:** renew an expired sign-in before answering from the cache, and stop after a day without one ([#1045](https://github.com/andrewheberle/flarefs/issues/1045)) ([10dc98f](https://github.com/andrewheberle/flarefs/commit/10dc98f18553a17877c6d5f576d6f610cf270245))
* refuse a file with too many chunks for a Volume early, and keep its content ([#1091](https://github.com/andrewheberle/flarefs/issues/1091)) ([2df7fdd](https://github.com/andrewheberle/flarefs/commit/2df7fdd30f67b91cbda5a3a25a3cbf9a216966fc))
* **server:** don't leave a file locked when a connection closes behind a Renew ([#1094](https://github.com/andrewheberle/flarefs/issues/1094)) ([6379156](https://github.com/andrewheberle/flarefs/commit/6379156fbfbd5abf7fe8fb15d45521656395f4c3))
* **web:** wrap a long name that has no spaces ([#1050](https://github.com/andrewheberle/flarefs/issues/1050)) ([83881d4](https://github.com/andrewheberle/flarefs/commit/83881d4385623e78ff28b83b95b06a9dafdfcb83))

## [0.11.2](https://github.com/andrewheberle/flarefs/compare/v0.11.1...v0.11.2) (2027-01-02)


### Bug Fixes

* **server:** keep a burst of renames from failing a Backup ([#1038](https://github.com/andrewheberle/flarefs/issues/1038)) ([9ba39a0](https://github.com/andrewheberle/flarefs/commit/9ba39a0f05d702e1f920b78aae02a161d516408e))
* **server:** remember every Rollback that was begun ([#1042](https://github.com/andrewheberle/flarefs/issues/1042)) ([7877645](https://github.com/andrewheberle/flarefs/commit/7877645d71782aace0a21c9eb807ae23caf9e6f2))

## [0.11.1](https://github.com/andrewheberle/flarefs/compare/v0.11.0...v0.11.1) (2027-01-01)


### Bug Fixes

* **client:** bring a mount the server refused back once it's let in ([#900](https://github.com/andrewheberle/flarefs/issues/900)) ([a013636](https://github.com/andrewheberle/flarefs/commit/a013636645d8f96c0017b7819156250741fb02f2))
* **client:** count a deleted file's allocated space once while it's still open ([f77597d](https://github.com/andrewheberle/flarefs/commit/f77597d6a01133430eb4d973d315c374d90cc2a1))
* **client:** count no older version's changes against the free space after a save ([#1008](https://github.com/andrewheberle/flarefs/issues/1008)) ([6ab5a99](https://github.com/andrewheberle/flarefs/commit/6ab5a99de2e59f7d16af9bdc6ae490a581f30bd4))
* **client:** don't say a restore from history worked after a Rollback ([#901](https://github.com/andrewheberle/flarefs/issues/901)) ([e8aa5d2](https://github.com/andrewheberle/flarefs/commit/e8aa5d2dadcbfd7e7cb20eb22199f6fd3fbf32be))
* **client:** follow the browser's dark setting on the page that flarefs login ends on ([#934](https://github.com/andrewheberle/flarefs/issues/934)) ([11a3933](https://github.com/andrewheberle/flarefs/commit/11a3933026d6deadb50375d013d2fe4e521e2b73))
* **client:** give the size and times of a save that finishes as they're asked for ([#835](https://github.com/andrewheberle/flarefs/issues/835)) ([11bff38](https://github.com/andrewheberle/flarefs/commit/11bff385e2590a303fe8babb9c27e66eee9fce75))
* **client:** keep a folder's listing when this Session renames it on Linux ([#936](https://github.com/andrewheberle/flarefs/issues/936)) ([4e13eb0](https://github.com/andrewheberle/flarefs/commit/4e13eb0e2cadd026129505d7dbf85f6cef95baab))
* **client:** keep a Working copy committable when a failed write can't be cut back ([#894](https://github.com/andrewheberle/flarefs/issues/894)) ([1cbd794](https://github.com/andrewheberle/flarefs/commit/1cbd794a94b5b23f68e5157f254b8213f951e27b))
* **client:** keep following the sign-in until a stopped mount is unmounted ([#1000](https://github.com/andrewheberle/flarefs/issues/1000)) ([20d503c](https://github.com/andrewheberle/flarefs/commit/20d503c687f0f55ff92f83c6422bb2cbeedf0552))
* **client:** keep newer unsaved changes counted when an open of an older version closes ([f77597d](https://github.com/andrewheberle/flarefs/commit/f77597d6a01133430eb4d973d315c374d90cc2a1))
* **client:** keep the free space right when another Device resizes a file held here ([#937](https://github.com/andrewheberle/flarefs/issues/937)) ([8cb831f](https://github.com/andrewheberle/flarefs/commit/8cb831f828bfa6573b1281d33ccb6b77e948a586))
* **client:** keep unsealed Working copies unread, and warn of key files everyone can read ([#1018](https://github.com/andrewheberle/flarefs/issues/1018)) ([3c1edd9](https://github.com/andrewheberle/flarefs/commit/3c1edd91a0c2f6061ff3f4731ff1e7f0f2bca0ca))
* **client:** log each new outage during a Backup, and the time left to retry ([#999](https://github.com/andrewheberle/flarefs/issues/999)) ([b2c0131](https://github.com/andrewheberle/flarefs/commit/b2c0131a1e615d25b247367f855b3dad566263d3))
* **client:** log when requests to a Backup's bucket fail and are tried again ([#1006](https://github.com/andrewheberle/flarefs/issues/1006)) ([4289e28](https://github.com/andrewheberle/flarefs/commit/4289e28a9575ac1c9c915982573daf0b78b008a1))
* **client:** publish what's in progress, so the scenario suite's counts miss no late reply ([#830](https://github.com/andrewheberle/flarefs/issues/830)) ([51a6687](https://github.com/andrewheberle/flarefs/commit/51a6687069f971aeb6b7ab7f35edf80b1254c39f))
* **client:** refuse every call once a service key is refused ([#946](https://github.com/andrewheberle/flarefs/issues/946)) ([5735ae0](https://github.com/andrewheberle/flarefs/commit/5735ae06b4b1f4b78b6ae5bcd094aa95a15514f4))
* **client:** show WinFsp's copyright notice in the Windows client, its installer and the docs ([#1017](https://github.com/andrewheberle/flarefs/issues/1017)) ([4c45245](https://github.com/andrewheberle/flarefs/commit/4c452450160b4a41ee8bfe88b2a9b346b07509e7))
* **client:** trust less of what the server sends ([#978](https://github.com/andrewheberle/flarefs/issues/978)) ([b229944](https://github.com/andrewheberle/flarefs/commit/b2299445b4d8aca663a5df481a60b964ab48869d))
* keep chunk hashes out of errors, logs and traces ([#963](https://github.com/andrewheberle/flarefs/issues/963)) ([86cb501](https://github.com/andrewheberle/flarefs/commit/86cb501b3760ca017f1fe7dfe625b877f76f1fb1))
* **server:** ask before signing in the command line ([#1022](https://github.com/andrewheberle/flarefs/issues/1022)) ([a273db2](https://github.com/andrewheberle/flarefs/commit/a273db2e4a6eaa390facd20f1ced91acea661fb2))
* **server:** follow the browser's dark setting on the sign-in, consent and error pages ([#899](https://github.com/andrewheberle/flarefs/issues/899)) ([4406e78](https://github.com/andrewheberle/flarefs/commit/4406e78745971f9f019b734596f041215ccb32da))
* **server:** leave no record of a file deleted without ever being saved ([#892](https://github.com/andrewheberle/flarefs/issues/892)) ([2d995b8](https://github.com/andrewheberle/flarefs/commit/2d995b8c7f18cd57e208470868e52699009b648d))
* **server:** make no new key while a Rollback is starting ([f974664](https://github.com/andrewheberle/flarefs/commit/f974664d6f131e8df49e06522dc427d6d3631338))
* **server:** refuse an Open whose disposition is unknown ([#938](https://github.com/andrewheberle/flarefs/issues/938)) ([95eef4b](https://github.com/andrewheberle/flarefs/commit/95eef4b1c4333153c0b341bd4551ccc0019cd5fb))
* **server:** refuse an oversized message before decoding it ([#957](https://github.com/andrewheberle/flarefs/issues/957)) ([1363235](https://github.com/andrewheberle/flarefs/commit/1363235e87317d5d52f4d27f6199af48598ac4d9))
* **server:** refuse the next page of a file that changed while an agent was reading it ([#1015](https://github.com/andrewheberle/flarefs/issues/1015)) ([66dd774](https://github.com/andrewheberle/flarefs/commit/66dd774062937881057031585db67d45fe74544c))
* **server:** reserve more device names, and refuse control characters in machine names ([#968](https://github.com/andrewheberle/flarefs/issues/968)) ([a190ca5](https://github.com/andrewheberle/flarefs/commit/a190ca5a7f2275c09d16ad088c17da675b3bcf95))
* **server:** return only real images to agents, and mark files' text and names as data ([#980](https://github.com/andrewheberle/flarefs/issues/980)) ([380e83b](https://github.com/andrewheberle/flarefs/commit/380e83b0fe66fbf0384fedbc1bf29a88439c23c8))
* **server:** sign a Rollback's marker, and check it before applying it ([f974664](https://github.com/andrewheberle/flarefs/commit/f974664d6f131e8df49e06522dc427d6d3631338))
* **server:** stop web downloads of large files failing partway ([#1013](https://github.com/andrewheberle/flarefs/issues/1013)) ([2a49c34](https://github.com/andrewheberle/flarefs/commit/2a49c34236b324e7724e4dbbdc4a03508fdabb37))
* **server:** tidy an MCP client's name before the consent page shows it ([#891](https://github.com/andrewheberle/flarefs/issues/891)) ([8976d88](https://github.com/andrewheberle/flarefs/commit/8976d88f4f57f85efa13282ce9d48913bf027ba2))
* show a file's name in traces and logs only by what clearly is its extension ([#839](https://github.com/andrewheberle/flarefs/issues/839)) ([4836c55](https://github.com/andrewheberle/flarefs/commit/4836c55718f8c8229bb3dd0c03e255ad3057cadb))
* **web:** add the missing response headers, and deploy no source maps ([#990](https://github.com/andrewheberle/flarefs/issues/990)) ([f2ac778](https://github.com/andrewheberle/flarefs/commit/f2ac7786925ed0a682dfa64216ed894e948c8a4b))
* **web:** don't blame someone else when a rename that already worked is tried again ([#996](https://github.com/andrewheberle/flarefs/issues/996)) ([47e2186](https://github.com/andrewheberle/flarefs/commit/47e2186ac8c65cebdf4b697a5cb4d212a5d3a6e2))
* **web:** give text fields an edge that can be seen, and keep Sign out beside the heading on a phone ([#970](https://github.com/andrewheberle/flarefs/issues/970)) ([c3fa028](https://github.com/andrewheberle/flarefs/commit/c3fa028dc2314e61fec578bdf438876d6ce7f71f))
* **web:** keep the actions in view in a long folder, and the focus clear of the upload list ([#981](https://github.com/andrewheberle/flarefs/issues/981)) ([a7fb4ef](https://github.com/andrewheberle/flarefs/commit/a7fb4ef9eee6ed28aa8be03dcfe5ebe4cfeb2cc7))
* **web:** keep the keyboard focus when moving between folders and after a delete ([#912](https://github.com/andrewheberle/flarefs/issues/912)) ([bbe83f7](https://github.com/andrewheberle/flarefs/commit/bbe83f7c5cdf5ae6db11f792f45042ab8530347b))
* **web:** keep the listing, the selection and an open dialog when the connection drops ([#897](https://github.com/andrewheberle/flarefs/issues/897)) ([11d022e](https://github.com/andrewheberle/flarefs/commit/11d022eaf84eea5bd37f92484778111ae8653966))
* **web:** offer Try again, in plain words, when the start page or a folder can't load ([#960](https://github.com/andrewheberle/flarefs/issues/960)) ([68d9b26](https://github.com/andrewheberle/flarefs/commit/68d9b26d0139f76bff0e453af4b91571ecc987a5))
* **web:** reconnect when someone else signs in as the page reconnects ([#973](https://github.com/andrewheberle/flarefs/issues/973)) ([afbaca3](https://github.com/andrewheberle/flarefs/commit/afbaca35c30da9ba1d646e29b46248394bbdf02d))
* **web:** tell screen readers about loading, the connection and how many are selected ([#941](https://github.com/andrewheberle/flarefs/issues/941)) ([d95f3bc](https://github.com/andrewheberle/flarefs/commit/d95f3bc3d45bbe43d67d518ea7b4be144f8a150a))


### Performance Improvements

* **client:** bound the prefetches that other machines' saves start ([#842](https://github.com/andrewheberle/flarefs/issues/842)) ([b61d5e1](https://github.com/andrewheberle/flarefs/commit/b61d5e10cfd98ccc19738b430b4d745cae5befc5))
* empty the Working copy locally on a Windows overwrite ([#1014](https://github.com/andrewheberle/flarefs/issues/1014)) ([df8814e](https://github.com/andrewheberle/flarefs/commit/df8814ef914a987d9d2642a0bcf289a493bcfb5a))
* return a file's extents with its Open ([#893](https://github.com/andrewheberle/flarefs/issues/893)) ([d019e36](https://github.com/andrewheberle/flarefs/commit/d019e36a2004f525ab77589b94e14a6046660eed))
* **server:** stop each rename and delete reading every name left in the last hour ([#905](https://github.com/andrewheberle/flarefs/issues/905)) ([7ac6720](https://github.com/andrewheberle/flarefs/commit/7ac6720db0a5456701ad68fb1c8339ca1c718127))

## [0.11.0](https://github.com/andrewheberle/flarefs/compare/v0.10.0...v0.11.0) (2026-12-26)


### Features

* **client:** answer fallocate on Linux, for plain and KEEP_SIZE ranges ([#733](https://github.com/andrewheberle/flarefs/issues/733)) ([7e3915f](https://github.com/andrewheberle/flarefs/commit/7e3915f7a7d79db6e5b91d7614a2848b7c8a88a9))
* **client:** keep Backups in S3-compatible buckets ([#725](https://github.com/andrewheberle/flarefs/issues/725)) ([266833c](https://github.com/andrewheberle/flarefs/commit/266833c1345c0d4a9fc0f0866c8f115efd5a5e78))
* give each Volume read-only Viewers, held to it by the server ([#823](https://github.com/andrewheberle/flarefs/issues/823)) ([c3eb075](https://github.com/andrewheberle/flarefs/commit/c3eb0759d0b76cc5a51f062520168b466f481100))
* record deleted folders, and restore them from history ([#790](https://github.com/andrewheberle/flarefs/issues/790)) ([a0d155f](https://github.com/andrewheberle/flarefs/commit/a0d155fe6f94bda0e8ecfc2eb6ea9216c56bd0ef))
* record when and by whom each file changed, and the names files leave ([#769](https://github.com/andrewheberle/flarefs/issues/769)) ([71c561e](https://github.com/andrewheberle/flarefs/commit/71c561e35217c746f90153237051803d1d35212d))
* **server:** read PDF, Word, Excel and OpenDocument text over MCP with Workers AI ([#761](https://github.com/andrewheberle/flarefs/issues/761)) ([dfb37cf](https://github.com/andrewheberle/flarefs/commit/dfb37cf545c0171078178cc8197548268a56b1e9))


### Bug Fixes

* **client:** answer reads of chunks that can't be cached, and make room on a full disk ([#750](https://github.com/andrewheberle/flarefs/issues/750)) ([9238c3d](https://github.com/andrewheberle/flarefs/commit/9238c3dff219d782c56440e7d33cf20c0356df30))
* **client:** give up a removed file's unsaved changes as the reply arrives ([#786](https://github.com/andrewheberle/flarefs/issues/786)) ([79135e3](https://github.com/andrewheberle/flarefs/commit/79135e3b90814a077a75511e5f19684d16dcdaef))
* **client:** keep a mount up, Signed out, when its sign-in ends ([#770](https://github.com/andrewheberle/flarefs/issues/770)) ([7a02902](https://github.com/andrewheberle/flarefs/commit/7a0290263d54de05ba6c7639358f0c3d3d4c07c4))
* **client:** keep an open made during this machine's own save on the same version ([#757](https://github.com/andrewheberle/flarefs/issues/757)) ([493cab0](https://github.com/andrewheberle/flarefs/commit/493cab0ce5f18d02cba4f3765dd16d461fc4b234))
* **client:** stop a Backup or repair that can't reach the server after 30 seconds, and say why it retries ([#780](https://github.com/andrewheberle/flarefs/issues/780)) ([febd693](https://github.com/andrewheberle/flarefs/commit/febd693164cb036a56cd1f9d9ed243a0935089c5))
* **client:** stop a file just saved on Linux from reading as empty or losing its start to an append ([#808](https://github.com/andrewheberle/flarefs/issues/808)) ([83de711](https://github.com/andrewheberle/flarefs/commit/83de7111968d34753f37c5af61f6864bac8c7472))
* **client:** stop the first write waiting for the Working copy's base to reach the disk ([#752](https://github.com/andrewheberle/flarefs/issues/752)) ([6a6c389](https://github.com/andrewheberle/flarefs/commit/6a6c389c040a8e5083a06e5e63034bce44f8d5d6))
* **deps:** update dependency fflate to v0.8.3 [security] ([#798](https://github.com/andrewheberle/flarefs/issues/798)) ([f654b33](https://github.com/andrewheberle/flarefs/commit/f654b332f6cf1640f9983416ea97e8c1b8a1bb5b))
* **deps:** update dependency jsdom to v31 ([#805](https://github.com/andrewheberle/flarefs/issues/805)) ([2e02b85](https://github.com/andrewheberle/flarefs/commit/2e02b854fe81eede617195f89f78faf15778d9b3))
* **server:** stop accepting the old Chunk pass header ([#779](https://github.com/andrewheberle/flarefs/issues/779)) ([89c533e](https://github.com/andrewheberle/flarefs/commit/89c533e3706aa3a06f3cbdb7362b75428869e037))


### Performance Improvements

* **client:** bound the extents cache ([#785](https://github.com/andrewheberle/flarefs/issues/785)) ([36da1af](https://github.com/andrewheberle/flarefs/commit/36da1af8767b6feb11548db7397572f8788b77f1))
* **client:** keep small files quick to open while a large file downloads ([#760](https://github.com/andrewheberle/flarefs/issues/760)) ([a35866b](https://github.com/andrewheberle/flarefs/commit/a35866bf3703440c355f5be95950aec02165ad4a))
* keep the folder listing after this Session deletes a file on Windows ([#764](https://github.com/andrewheberle/flarefs/issues/764)) ([02767d3](https://github.com/andrewheberle/flarefs/commit/02767d37b4528119cde44187b846db0d33a87e12))

## [0.10.0](https://github.com/andrewheberle/flarefs/compare/v0.9.0...v0.10.0) (2026-12-25)


### Features

* **client:** print flarefs history as JSON lines with --json ([#722](https://github.com/andrewheberle/flarefs/issues/722)) ([2afc7a2](https://github.com/andrewheberle/flarefs/commit/2afc7a2be3386c61acb41c253131e8c7a7bfa537))
* **server:** log each restore of a Generation or a deleted file ([#686](https://github.com/andrewheberle/flarefs/issues/686)) ([023f501](https://github.com/andrewheberle/flarefs/commit/023f501b99433733675db29a9e9519878a26e6ac))
* **server:** recover deleted empty files, and attributes and dates, from Generation history ([#706](https://github.com/andrewheberle/flarefs/issues/706)) ([1042892](https://github.com/andrewheberle/flarefs/commit/104289246912733f449d0accf56fd154edbb509a))


### Bug Fixes

* **client:** drop unsaved changes of a file replaced here on Windows ([#718](https://github.com/andrewheberle/flarefs/issues/718)) ([4c14089](https://github.com/andrewheberle/flarefs/commit/4c14089640332de59b1cc11c32791ad63bda0e40))
* **client:** find out whether a save whose reply was lost landed ([#732](https://github.com/andrewheberle/flarefs/issues/732)) ([bb4ab31](https://github.com/andrewheberle/flarefs/commit/bb4ab31bed21f0dfa18bb2312a4044d16a7acb95))
* **client:** keep a connection whose ping is late while replies arrive ([#720](https://github.com/andrewheberle/flarefs/issues/720)) ([7e3b15c](https://github.com/andrewheberle/flarefs/commit/7e3b15cd0ecf3463ee8e5006383bcb231a051449))
* **client:** report a full local disk as disk full on Windows, and log it ([#719](https://github.com/andrewheberle/flarefs/issues/719)) ([bbec0c1](https://github.com/andrewheberle/flarefs/commit/bbec0c14b581215cfb7318fecb749cfe593e336e))
* **client:** resend an upload whose reused connection was closed ([#700](https://github.com/andrewheberle/flarefs/issues/700)) ([397389e](https://github.com/andrewheberle/flarefs/commit/397389e95f05e1f88e1d05946d213a0edbc78493))
* **client:** save Conflicted and Recovered copies in one CreateFile ([#688](https://github.com/andrewheberle/flarefs/issues/688)) ([77860a4](https://github.com/andrewheberle/flarefs/commit/77860a49f1a6cef0cae6022711a3bcdc62aa6318))
* **client:** stop restore --to-volume if the Volume is rolled back while it runs ([#743](https://github.com/andrewheberle/flarefs/issues/743)) ([ce542d2](https://github.com/andrewheberle/flarefs/commit/ce542d2338717ff6cdeecaa96958f98da0fe12a3))
* **server:** apply a changed users list when a Session renews ([#746](https://github.com/andrewheberle/flarefs/issues/746)) ([6ea4d92](https://github.com/andrewheberle/flarefs/commit/6ea4d92c5b84aab4f4ae25c65e5af6f4cd7b4e9b))

## [0.9.0](https://github.com/andrewheberle/flarefs/compare/v0.8.1...v0.9.0) (2026-12-24)


### ⚠ BREAKING CHANGES

* **client:** an http:// server URL on another machine is refused, with exit status 78. Change it to https:// in scripts, systemd units and config.json, then run flarefs login with the https:// address. The old credential was sent unencrypted, so remove the old sign-in with flarefs logout, and ask your operator to revoke its Grant, or to replace the Service account key.
* **client:** --cache-dir is no longer a flag of login, history and restore. With an ordinary sign-in, a mount with a custom cache folder becomes the machine's Device: unmount it cleanly before upgrading, as unsaved changes left in that folder can't be opened afterwards, then run flarefs login. Device settings given to that folder's own Device no longer apply to it. Mounts with the default cache folder or a service key carry on as before.

### Features

* **client:** list who has a file open with flarefs holders ([#600](https://github.com/andrewheberle/flarefs/issues/600)) ([9901a79](https://github.com/andrewheberle/flarefs/commit/9901a799bc1fcea8574388efae0d8fd839e25cf8))
* **client:** refuse plain HTTP to another machine for every server URL ([70b9db2](https://github.com/andrewheberle/flarefs/commit/70b9db23e9466f6d782b3173bc48e8cb097678ad))
* **client:** send W3C trace context with each chunk request ([#672](https://github.com/andrewheberle/flarefs/issues/672)) ([bbb10c7](https://github.com/andrewheberle/flarefs/commit/bbb10c70979bc4a0ffc101f81e1124e72baae1ce))
* **server:** describe calls and chunk requests in the Worker's traces ([#553](https://github.com/andrewheberle/flarefs/issues/553)) ([88a78ec](https://github.com/andrewheberle/flarefs/commit/88a78ec5bdfb454a6e5cb06ec917bdfce1a8f282))
* **web:** create folders, and rename, move and delete ([#599](https://github.com/andrewheberle/flarefs/issues/599)) ([3857087](https://github.com/andrewheberle/flarefs/commit/3857087c51155abb293c7fad8b232e17aa0c30de))
* **web:** upload files ([#604](https://github.com/andrewheberle/flarefs/issues/604)) ([fae2c55](https://github.com/andrewheberle/flarefs/commit/fae2c55b845d0922e828d7d3fe12d05df4397827))


### Bug Fixes

* **client:** commit writes made through a mapping after the file's close on Linux ([#588](https://github.com/andrewheberle/flarefs/issues/588)) ([b939bc2](https://github.com/andrewheberle/flarefs/commit/b939bc29296c2cbec0ee88274224f234bfeabda5))
* **client:** commit writes made through a view after the file's close on Windows ([#590](https://github.com/andrewheberle/flarefs/issues/590)) ([dc6127b](https://github.com/andrewheberle/flarefs/commit/dc6127b243b4fa5899b1690d3e92c0e03d5aceaa))
* **client:** delete only the file that was marked for deletion ([#614](https://github.com/andrewheberle/flarefs/issues/614)) ([716da03](https://github.com/andrewheberle/flarefs/commit/716da03c84d7409b2e9a7905e22b8cca9fef7fc1))
* **client:** download a cached chunk again when its file is missing ([#568](https://github.com/andrewheberle/flarefs/issues/568)) ([ac13503](https://github.com/andrewheberle/flarefs/commit/ac1350389f9a90426e59055c8092b3073538ac79))
* **client:** keep a deleted file for the programs here that still have it open ([#620](https://github.com/andrewheberle/flarefs/issues/620)) ([3fefd89](https://github.com/andrewheberle/flarefs/commit/3fefd894fdd3e8a8ff5dd21434cb9b7074033412))
* **client:** keep open versions of a file apart in Linux's cache ([#622](https://github.com/andrewheberle/flarefs/issues/622)) ([8d8ad16](https://github.com/andrewheberle/flarefs/commit/8d8ad16897b47372e55cf9a5ce09675f2d42e7ab))
* **client:** keep two mounts of a Volume from sharing a cache folder ([#595](https://github.com/andrewheberle/flarefs/issues/595)) ([28cf567](https://github.com/andrewheberle/flarefs/commit/28cf5678315cd364302b2010e0f4c1cd87ef89f5))
* **client:** keep what's written through a view of an older version ([#628](https://github.com/andrewheberle/flarefs/issues/628)) ([9a78296](https://github.com/andrewheberle/flarefs/commit/9a78296918170656ad74a6c38e6c1f1fa5cc80c1))
* **client:** put a Working copy back after a write cut short ([#683](https://github.com/andrewheberle/flarefs/issues/683)) ([9351f43](https://github.com/andrewheberle/flarefs/commit/9351f433a75c6744e4a96e5527ad90268f1c5ec2))
* **client:** read one version of a file through each open ([#618](https://github.com/andrewheberle/flarefs/issues/618)) ([731f65d](https://github.com/andrewheberle/flarefs/commit/731f65d54caa1b3f058e009f1039d416c1cfb7e5))
* **client:** record a call's reply in the caches before a newer push ([#612](https://github.com/andrewheberle/flarefs/issues/612)) ([8353fc2](https://github.com/andrewheberle/flarefs/commit/8353fc2785f2e9a8134754a73410b507edf550f5))
* **client:** refuse opens on Windows that could show an older version's mapped pages ([#667](https://github.com/andrewheberle/flarefs/issues/667)) ([0061d03](https://github.com/andrewheberle/flarefs/commit/0061d0308433b934d8c27a1709419afc5922db8c))
* **client:** refuse to open a file another machine replaced while the old one is open here ([#596](https://github.com/andrewheberle/flarefs/issues/596)) ([3cb3c4a](https://github.com/andrewheberle/flarefs/commit/3cb3c4adf795a0dd19339448f89682a1128eac8f))
* **client:** show open readers on Linux what this machine saves ([#621](https://github.com/andrewheberle/flarefs/issues/621)) ([187ad8d](https://github.com/andrewheberle/flarefs/commit/187ad8d7d8521d20c526cb5496f3b82d1e216b36))
* **client:** time out a stalled chunk transfer and retry it ([#591](https://github.com/andrewheberle/flarefs/issues/591)) ([e69763a](https://github.com/andrewheberle/flarefs/commit/e69763ab54226ab5d7cf02897b200b20675cbbe6))
* **client:** use one Device for every cache folder on a machine ([4b886c1](https://github.com/andrewheberle/flarefs/commit/4b886c1fd17f8d256da07ba495127da5abcb3fca))
* **deps:** update module github.com/prometheus/common to v0.75.0 ([#643](https://github.com/andrewheberle/flarefs/issues/643)) ([2efdaf0](https://github.com/andrewheberle/flarefs/commit/2efdaf04e594010b966d71b1eacb98d7fedd7a0e))
* **server:** record a held Commit's wait on its own span ([#561](https://github.com/andrewheberle/flarefs/issues/561)) ([6152ecf](https://github.com/andrewheberle/flarefs/commit/6152ecfaf0cf68584dc8aec3c44e352fd60c1865))
* **web:** leave no empty file when an upload's connection drops ([#632](https://github.com/andrewheberle/flarefs/issues/632)) ([d8bd2f2](https://github.com/andrewheberle/flarefs/commit/d8bd2f287cddfe7b70d84166c41029547adc18b9))
* **web:** refuse a file dropped just as the connection goes ([#627](https://github.com/andrewheberle/flarefs/issues/627)) ([5e89c07](https://github.com/andrewheberle/flarefs/commit/5e89c0757d4e6a8847aad10f875ca89361112f2e))


### Performance Improvements

* catch up from the changes log when a client reconnects ([#606](https://github.com/andrewheberle/flarefs/issues/606)) ([d87aa10](https://github.com/andrewheberle/flarefs/commit/d87aa10f98715fefb08b8e6d4f23de6250f6bbea))
* **client:** answer Windows folder opens from the cache unless they ask for delete access ([#646](https://github.com/andrewheberle/flarefs/issues/646)) ([ac89ba5](https://github.com/andrewheberle/flarefs/commit/ac89ba509c519e5a725d4d16ea35292cdeedb276))
* **client:** fetch only the chunks a re-cut needs around a change ([#562](https://github.com/andrewheberle/flarefs/issues/562)) ([abb9993](https://github.com/andrewheberle/flarefs/commit/abb99939d7cb83b36cde31fe970345bdd960afc6))
* **client:** give a folder this Session just created an empty listing ([#565](https://github.com/andrewheberle/flarefs/issues/565)) ([a4754e7](https://github.com/andrewheberle/flarefs/commit/a4754e7544a6b2f8c35321ab036f54ad2ba867d9))
* **client:** keep folder listings across restarts ([#649](https://github.com/andrewheberle/flarefs/issues/649)) ([51a8312](https://github.com/andrewheberle/flarefs/commit/51a8312126ad250cdca1ba210a410dcb601b6493))
* **client:** let a Commit's chunk fetches use every transfer slot ([#560](https://github.com/andrewheberle/flarefs/issues/560)) ([f0ebf04](https://github.com/andrewheberle/flarefs/commit/f0ebf04ed68db08afbfaa642c5ca340ee74447f2))
* **client:** measure readahead in bytes, not in chunks ([#647](https://github.com/andrewheberle/flarefs/issues/647)) ([7e92f60](https://github.com/andrewheberle/flarefs/commit/7e92f60e76040a8cfceed0c99f36604389aaf676))
* **client:** prefetch a file open here when another Session changes it ([#641](https://github.com/andrewheberle/flarefs/issues/641)) ([40fe465](https://github.com/andrewheberle/flarefs/commit/40fe465b04fcbac75e6bda0789e39f77ca7e2bec))
* **client:** refuse a clash with this Session's own Share modes before asking the server ([#571](https://github.com/andrewheberle/flarefs/issues/571)) ([5d5f7a8](https://github.com/andrewheberle/flarefs/commit/5d5f7a81d9eb111d618e5d74edf08d74862ee7b5))
* **client:** release a Handle at an overwrite or a close without waiting ([#636](https://github.com/andrewheberle/flarefs/issues/636)) ([e580df9](https://github.com/andrewheberle/flarefs/commit/e580df9e03bcd34e9538d28d22365fab61ec21da))
* **server:** put an uploaded chunk in the edge cache ([#564](https://github.com/andrewheberle/flarefs/issues/564)) ([89c7825](https://github.com/andrewheberle/flarefs/commit/89c782582ac4fe23a92b8a78a1059db659fc1c65))

## [0.8.1](https://github.com/andrewheberle/flarefs/compare/v0.8.0...v0.8.1) (2026-12-20)


### Bug Fixes

* send the Chunk pass in a header Workers Logs redact ([#549](https://github.com/andrewheberle/flarefs/issues/549)) ([297e523](https://github.com/andrewheberle/flarefs/commit/297e5238d5efb8fb1530a1b3d566818d8b370df4))

## [0.8.0](https://github.com/andrewheberle/flarefs/compare/v0.7.0...v0.8.0) (2026-12-20)


### Features

* **client:** apply Device settings from the first Hello ([#536](https://github.com/andrewheberle/flarefs/issues/536)) ([836b545](https://github.com/andrewheberle/flarefs/commit/836b545dce5d8faccac0c2928ea91d376e6333c0))
* **client:** check that a Backup is whole and can be opened ([#534](https://github.com/andrewheberle/flarefs/issues/534)) ([8a88b03](https://github.com/andrewheberle/flarefs/commit/8a88b03171025607c7e6c03ee0cf30ad2fb5ad96))
* **client:** list the snapshots and files in a Backup ([#503](https://github.com/andrewheberle/flarefs/issues/503)) ([2bac1ad](https://github.com/andrewheberle/flarefs/commit/2bac1addd38fe162dbfd2d619776309a234da4a0))
* **client:** prune a Backup's old snapshots ([#537](https://github.com/andrewheberle/flarefs/issues/537)) ([ab5ad1b](https://github.com/andrewheberle/flarefs/commit/ab5ad1b57d0645155713ae0ac25c12666d9ec734))
* **client:** push logs over OTLP with --logs ([#541](https://github.com/andrewheberle/flarefs/issues/541)) ([1c16e06](https://github.com/andrewheberle/flarefs/commit/1c16e062827f9d0326fe517dd4eff18aa8aff303))
* **client:** push metrics over OTLP with --metrics ([#538](https://github.com/andrewheberle/flarefs/issues/538)) ([a2bd7ae](https://github.com/andrewheberle/flarefs/commit/a2bd7ae78558f0d5313b52e60378c264c1dab8ea))
* **client:** restore a whole Volume with flarefs restore --to-volume ([#526](https://github.com/andrewheberle/flarefs/issues/526)) ([f0046d0](https://github.com/andrewheberle/flarefs/commit/f0046d0368b68bd19ad1426df8944c4b37ef5ab8))
* **client:** restore files from a Backup into the Volume ([#523](https://github.com/andrewheberle/flarefs/issues/523)) ([96b2d37](https://github.com/andrewheberle/flarefs/commit/96b2d371001b28cf5549aeeae35ac42d8243b9cf))
* **client:** restore files from a Backup to a local folder ([#517](https://github.com/andrewheberle/flarefs/issues/517)) ([bef7f85](https://github.com/andrewheberle/flarefs/commit/bef7f8505286fd835e99fcbf704d3100cfe2ae84))
* **client:** restore several files at once to a Volume ([#530](https://github.com/andrewheberle/flarefs/issues/530)) ([d4ef93a](https://github.com/andrewheberle/flarefs/commit/d4ef93a1433bc4099051f6a3e44c7a0cd288b8df))
* **client:** schedule Backups with systemd units and a container image ([#500](https://github.com/andrewheberle/flarefs/issues/500)) ([4a7536a](https://github.com/andrewheberle/flarefs/commit/4a7536a25251958ee4ef9c7506e3ba6679973d64))
* **client:** send the Session's Chunk pass on chunk requests ([03a0d81](https://github.com/andrewheberle/flarefs/commit/03a0d81d6120c50ffe26ee4a42d84310f5510ceb))
* **client:** take Backups of a Volume into a local folder ([#498](https://github.com/andrewheberle/flarefs/issues/498)) ([89f63bd](https://github.com/andrewheberle/flarefs/commit/89f63bdc65b20fd3a4491f56fab8499a83f0dd4e))
* give a Volume an Incarnation, and react in the client when a Rollback changes it ([#493](https://github.com/andrewheberle/flarefs/issues/493)) ([392b27a](https://github.com/andrewheberle/flarefs/commit/392b27a7c94155a03922f6ce4b1cea12cf704ec0))
* repair a Volume's lost chunks from a Backup ([#531](https://github.com/andrewheberle/flarefs/issues/531)) ([98079ba](https://github.com/andrewheberle/flarefs/commit/98079ba4461ced370a441fe477243837b9693a8f))
* send Device settings in HelloResult ([29821dc](https://github.com/andrewheberle/flarefs/commit/29821dced09a1f24ad34e8e022bb21e5ca64f03c))
* **server:** accept Commits that send only the extents that changed ([#487](https://github.com/andrewheberle/flarefs/issues/487)) ([242d73e](https://github.com/andrewheberle/flarefs/commit/242d73e10c5e8429ef3469bec9718e360d21cd9b))
* **server:** admin routes to set Device settings ([#535](https://github.com/andrewheberle/flarefs/issues/535)) ([d6b2862](https://github.com/andrewheberle/flarefs/commit/d6b28625f61ddd44048ca3e18bcf8615d0af31cb))
* **server:** authorize chunk requests by a Chunk pass, without KV ([#524](https://github.com/andrewheberle/flarefs/issues/524)) ([2601888](https://github.com/andrewheberle/flarefs/commit/2601888364c436567729a3331df377eabce55fe6))
* **server:** export a Volume, sealed, for Backups ([#497](https://github.com/andrewheberle/flarefs/issues/497)) ([0ade5c4](https://github.com/andrewheberle/flarefs/commit/0ade5c4ba7383e89fbcd123affaf44ec18f8bdba))
* **server:** let the operator roll a Volume back to a moment in the last 30 days ([#495](https://github.com/andrewheberle/flarefs/issues/495)) ([fc3b3b2](https://github.com/andrewheberle/flarefs/commit/fc3b3b2c081c0e0895e67458d02b3b90244381b3))


### Bug Fixes

* **client:** refuse an open for writing without waiting to log who has the file open ([#475](https://github.com/andrewheberle/flarefs/issues/475)) ([258078a](https://github.com/andrewheberle/flarefs/commit/258078a6d27020a57758df9a2da21ef3003667bd))
* **client:** renew a sign-in in turn with other processes on the Device ([#529](https://github.com/andrewheberle/flarefs/issues/529)) ([8a6daa1](https://github.com/andrewheberle/flarefs/commit/8a6daa1219f003bea9324a7aeb1b93cacd806552))
* **deps:** update dependency @cloudflare/workers-oauth-provider to v1.5.0 ([#463](https://github.com/andrewheberle/flarefs/issues/463)) ([5f946ef](https://github.com/andrewheberle/flarefs/commit/5f946ef84dc7651f94cebfb1ba97e2aa28e51bb0))
* **deps:** update mcp typescript sdk to v2.6.0 ([#479](https://github.com/andrewheberle/flarefs/issues/479)) ([e655d22](https://github.com/andrewheberle/flarefs/commit/e655d22764a9b37712b6904ab478916c46f3e05a))
* **deps:** update module github.com/coder/websocket to v1.8.17 ([#483](https://github.com/andrewheberle/flarefs/issues/483)) ([35e0643](https://github.com/andrewheberle/flarefs/commit/35e0643b136ed22f73c826cb72c5345e40096d0a))
* **deps:** update module go.opentelemetry.io/proto/otlp to v1.12.0 ([#540](https://github.com/andrewheberle/flarefs/issues/540)) ([baa332f](https://github.com/andrewheberle/flarefs/commit/baa332f9ec7aab7e8361320c4998bd6a68de1a8a))
* **server:** answer a client's WebSocket close ([#525](https://github.com/andrewheberle/flarefs/issues/525)) ([c582eb2](https://github.com/andrewheberle/flarefs/commit/c582eb2fe80f754fce735d5606f8345d185a47e3))
* **server:** close Sessions whose Grant has expired when revoking ([#539](https://github.com/andrewheberle/flarefs/issues/539)) ([1817155](https://github.com/andrewheberle/flarefs/commit/1817155945b562b52a3785de76a5342497f3ba00))
* **server:** refuse a Device at Hello from a sign-in tied to none ([29821dc](https://github.com/andrewheberle/flarefs/commit/29821dced09a1f24ad34e8e022bb21e5ca64f03c))
* **server:** refuse uploads with the Chunk pass of a sign-in logged out of ([03a0d81](https://github.com/andrewheberle/flarefs/commit/03a0d81d6120c50ffe26ee4a42d84310f5510ceb))


### Performance Improvements

* **client:** send only the extents that changed in a Commit ([#489](https://github.com/andrewheberle/flarefs/issues/489)) ([2d8362f](https://github.com/andrewheberle/flarefs/commit/2d8362ff4b6259c354a44b036d20adbc6ece5e58))
* read only what changed in a file's extents since the client's copy ([#490](https://github.com/andrewheberle/flarefs/issues/490)) ([7a4434b](https://github.com/andrewheberle/flarefs/commit/7a4434bd9a1ba04a6f0cf44c7a4229ac9af84f70))
* **server:** check only the chunks a Commit's base Generation lacks ([#481](https://github.com/andrewheberle/flarefs/issues/481)) ([cdce6cc](https://github.com/andrewheberle/flarefs/commit/cdce6cc91e58a2c9174ae68b1a6749b24b725c04))
* **server:** move stored extent lists to shared pages ([#485](https://github.com/andrewheberle/flarefs/issues/485)) ([3c1e81a](https://github.com/andrewheberle/flarefs/commit/3c1e81a475d4bb93c2979071ff1876b45019494b))
* **server:** share extent pages between Generations ([#482](https://github.com/andrewheberle/flarefs/issues/482)) ([a029a2d](https://github.com/andrewheberle/flarefs/commit/a029a2de154fb996300352f755eaed2f68a8100a))

## [0.7.0](https://github.com/andrewheberle/flarefs/compare/v0.6.0...v0.7.0) (2026-12-18)


### ⚠ BREAKING CHANGES

* **server:** a file open for writing on one machine can't be opened for writing, deleted or replaced from another. Give each machine its own log file, and close a database on one machine before opening it on another.

### Features

* **client:** renew a Session's sign-in in place ([#454](https://github.com/andrewheberle/flarefs/issues/454)) ([4f6088f](https://github.com/andrewheberle/flarefs/commit/4f6088fc5fc79b74868b01d2f5a86fb54675db46))
* **client:** resume a dropped Session on reconnect, keeping its Handles ([737b08b](https://github.com/andrewheberle/flarefs/commit/737b08b4782226a47a5efa73e137eac94684666c))
* **client:** show dotfiles as hidden on Windows ([#424](https://github.com/andrewheberle/flarefs/issues/424)) ([2e5d71c](https://github.com/andrewheberle/flarefs/commit/2e5d71c4df2f8547b37e602ff5e9bc1d13ee41ab))
* **server:** keep a dropped Session's Handles for 90 s, and resume the Session on reconnect ([737b08b](https://github.com/andrewheberle/flarefs/commit/737b08b4782226a47a5efa73e137eac94684666c))
* **server:** renew a Session's sign-in over its WebSocket ([#443](https://github.com/andrewheberle/flarefs/issues/443)) ([248c8bb](https://github.com/andrewheberle/flarefs/commit/248c8bb82e52c22e9c880d314ed563509a91278b))
* **server:** renew a web Session's sign-in through POST /v1/volumes/&lt;volume&gt;/session/renew, and give the expiry in HelloResult ([ebd4473](https://github.com/andrewheberle/flarefs/commit/ebd447310dd7aa6853877afd9a02921f1c1a8e69))
* **server:** take service keys with the mcp scope at /mcp ([#438](https://github.com/andrewheberle/flarefs/issues/438)) ([009d5c3](https://github.com/andrewheberle/flarefs/commit/009d5c3f2c644182127f8673b5a2214e51085894))
* **web:** leave hidden files and dotfiles out of listings ([#423](https://github.com/andrewheberle/flarefs/issues/423)) ([466ec08](https://github.com/andrewheberle/flarefs/commit/466ec088c93793e6c29e35e13b5fa0f350d69aab))
* **web:** renew a Session's sign-in through a Worker route ([ebd4473](https://github.com/andrewheberle/flarefs/commit/ebd447310dd7aa6853877afd9a02921f1c1a8e69))


### Bug Fixes

* **client:** don't save changes to a file this machine deleted while open ([59a9473](https://github.com/andrewheberle/flarefs/commit/59a9473b7d3d066034e30c693d09edcbc453159c))
* **client:** fail a flush waiting on a Commit that went to a Conflicted copy ([#455](https://github.com/andrewheberle/flarefs/issues/455)) ([86420a7](https://github.com/andrewheberle/flarefs/commit/86420a7797e89f82bb36073ba5353fcaf597140b))
* **client:** fail an open file whose content another machine changed ([#441](https://github.com/andrewheberle/flarefs/issues/441)) ([f55ec31](https://github.com/andrewheberle/flarefs/commit/f55ec31b0279f4874c5c11f710ccac516e05fe09))
* **client:** keep a file usable on Linux after it's unlinked while open ([59a9473](https://github.com/andrewheberle/flarefs/commit/59a9473b7d3d066034e30c693d09edcbc453159c))
* **client:** keep an allocation size asked for on Windows ([#412](https://github.com/andrewheberle/flarefs/issues/412)) ([a211654](https://github.com/andrewheberle/flarefs/commit/a21165430d252adce853b53c710b5197043d392d))
* **client:** refuse a name over 255 UTF-16 units with ENAMETOOLONG, or STATUS_OBJECT_NAME_INVALID on Windows ([f92286b](https://github.com/andrewheberle/flarefs/commit/f92286b67a9912504e0e50a83d70f7c00c88b868))
* **client:** set a file's times at once on truncation and O_TRUNC on Linux ([f92286b](https://github.com/andrewheberle/flarefs/commit/f92286b67a9912504e0e50a83d70f7c00c88b868))
* **client:** show the folder as it is now after rewinddir on Linux ([f92286b](https://github.com/andrewheberle/flarefs/commit/f92286b67a9912504e0e50a83d70f7c00c88b868))
* **server:** let only one Session at a time have a file open for writing ([21ab407](https://github.com/andrewheberle/flarefs/commit/21ab407d855a3383e4b8dc8658097028033196c5))
* show a folder's new times after a name in it changes ([#464](https://github.com/andrewheberle/flarefs/issues/464)) ([b907bc4](https://github.com/andrewheberle/flarefs/commit/b907bc4ba3e94486efbe3825dabf42d3049de73d))

## [0.6.0](https://github.com/andrewheberle/flarefs/compare/v0.5.0...v0.6.0) (2026-12-15)


### Features

* **client:** measure Commits of small writes to large files ([#373](https://github.com/andrewheberle/flarefs/issues/373)) ([c5f3a7c](https://github.com/andrewheberle/flarefs/commit/c5f3a7c797fe30d1721e06f24a98c36461668060))
* **client:** show a Volume's free space and refuse growth past its size ([#400](https://github.com/andrewheberle/flarefs/issues/400)) ([a6efffd](https://github.com/andrewheberle/flarefs/commit/a6efffd082a061836aa4e95ee6915d5455e349b4))
* **server:** give a Volume a size, and count and push its Used space ([#399](https://github.com/andrewheberle/flarefs/issues/399)) ([460c13a](https://github.com/andrewheberle/flarefs/commit/460c13a20e71d4403dceb8d3d2286b30f5972368))


### Bug Fixes

* **deps:** update module github.com/spf13/pflag to v1.1.0 ([#326](https://github.com/andrewheberle/flarefs/issues/326)) ([b7aee7d](https://github.com/andrewheberle/flarefs/commit/b7aee7d8dbec78ae2c25fe65beafddb08cbc3624))
* **deps:** update module github.com/zalando/go-keyring to v0.2.9 ([#378](https://github.com/andrewheberle/flarefs/issues/378)) ([7ec1f98](https://github.com/andrewheberle/flarefs/commit/7ec1f989bee1f40569774a244950134942072c12))


### Performance Improvements

* **client:** commit large files by re-chunking only their dirty ranges ([#375](https://github.com/andrewheberle/flarefs/issues/375)) ([b805fef](https://github.com/andrewheberle/flarefs/commit/b805fef76076106506ec1ab4a87a310c1573676c))
* **client:** fill Working copies sparsely from the file's chunks ([#379](https://github.com/andrewheberle/flarefs/issues/379)) ([ac03a0a](https://github.com/andrewheberle/flarefs/commit/ac03a0a48986fe7093876c01a60091976342fe3c))
* **client:** keep listings and lookups off a sparse Working copy's chunk fetch ([#388](https://github.com/andrewheberle/flarefs/issues/388)) ([e563c15](https://github.com/andrewheberle/flarefs/commit/e563c15e6d47d1f2e87fbb7cc48cdaf29c83affd))

## [0.5.0](https://github.com/andrewheberle/flarefs/compare/v0.4.0...v0.5.0) (2026-12-14)


### ⚠ BREAKING CHANGES

* clients' shared token is refused. Run flarefs login on each machine, give scripts and CI a service account's key, rename each Volume's "web" list to "users", then delete the FLAREFS_TOKEN secret.

### Features

* **client:** install the systemd units with the Linux packages ([#368](https://github.com/andrewheberle/flarefs/issues/368)) ([a19f505](https://github.com/andrewheberle/flarefs/commit/a19f50506d19a3ca655f704d954fa3d85af227a4))
* **client:** mount with a service account's key ([#361](https://github.com/andrewheberle/flarefs/issues/361)) ([c6dc876](https://github.com/andrewheberle/flarefs/commit/c6dc87673cf76534a58d13b175ba50d1de748ede))
* clients stop using the shared token ([4d7aea1](https://github.com/andrewheberle/flarefs/commit/4d7aea1fd1c6a236954aa33108ca7ff4f997bdbb))
* **server:** a read-only MCP server at /mcp ([#359](https://github.com/andrewheberle/flarefs/issues/359)) ([4a73b68](https://github.com/andrewheberle/flarefs/commit/4a73b68f394192c909bcb3c3bef76b344c9d551f))
* **server:** compare a file's Generations over MCP ([#367](https://github.com/andrewheberle/flarefs/issues/367)) ([aef1a45](https://github.com/andrewheberle/flarefs/commit/aef1a45b2b61e2577ee5e703be9529b17feb5c4e))
* **server:** service accounts with the client scope ([#360](https://github.com/andrewheberle/flarefs/issues/360)) ([25aa776](https://github.com/andrewheberle/flarefs/commit/25aa7768dec1576286f0d6ac91b7c543892e967d))


### Bug Fixes

* **server:** keep a revoked Grant revoked when a refresh was in flight ([#351](https://github.com/andrewheberle/flarefs/issues/351)) ([6fdcb4a](https://github.com/andrewheberle/flarefs/commit/6fdcb4a92b7f1e7966de7be9ed0d90350631b6d1))
* **server:** let the consent page's answer redirect on ([#363](https://github.com/andrewheberle/flarefs/issues/363)) ([df6bd93](https://github.com/andrewheberle/flarefs/commit/df6bd9396e8132a4926f922c5e55dc457633999b))
* **server:** read UTF-16 text with a byte order mark over MCP ([#364](https://github.com/andrewheberle/flarefs/issues/364)) ([f15e7f5](https://github.com/andrewheberle/flarefs/commit/f15e7f514ee2f6874fac2d84463bc24ae78bfda2))

## [0.4.0](https://github.com/andrewheberle/flarefs/compare/v0.3.0...v0.4.0) (2026-12-13)


### ⚠ BREAKING CHANGES

* the web hostname needs FLAREFS_OIDC, and refuses every request without it. Turn signing in on before deploying; the Cloudflare Access application can then be removed.

### Features

* **client:** build and test an MSI in CI ([#331](https://github.com/andrewheberle/flarefs/issues/331)) ([003b606](https://github.com/andrewheberle/flarefs/commit/003b6064f39d01706261aab7b3ef35c0e1d38f1b))
* **client:** flarefs login, a per-user config file, and the systemd unit on them ([#325](https://github.com/andrewheberle/flarefs/issues/325)) ([49c238e](https://github.com/andrewheberle/flarefs/commit/49c238efeff8a9f30d421dc159a50012b2193772))
* **client:** give flarefs.exe a version resource ([#330](https://github.com/andrewheberle/flarefs/issues/330)) ([c7a7078](https://github.com/andrewheberle/flarefs/commit/c7a707864308eeafcabc709aafbc64483ba3f9d4))
* **client:** run as a WinFsp Launcher child, with contrib/windows ([#328](https://github.com/andrewheberle/flarefs/issues/328)) ([c615fb5](https://github.com/andrewheberle/flarefs/commit/c615fb59aeb58a798f340da0fbecc89fe4f2058a))
* **client:** sign in through the server's OAuth server with flarefs login ([#343](https://github.com/andrewheberle/flarefs/issues/343)) ([eb2d905](https://github.com/andrewheberle/flarefs/commit/eb2d905f46f6f90ac3889655d2f058cd15f45c50))
* heal lost chunks from clients that still hold them ([#346](https://github.com/andrewheberle/flarefs/issues/346)) ([1c9a322](https://github.com/andrewheberle/flarefs/commit/1c9a322ee64bbd17e4cc5acc05984b23ec1307a9))
* list deleted files and restore them from their history ([#308](https://github.com/andrewheberle/flarefs/issues/308)) ([ea0a2a6](https://github.com/andrewheberle/flarefs/commit/ea0a2a62dc764a6f349b97e8fe54a84a46cae26c))
* **server:** sign users in through the Worker's own OAuth server ([#342](https://github.com/andrewheberle/flarefs/issues/342)) ([38b8684](https://github.com/andrewheberle/flarefs/commit/38b8684b499c07f1fe33c34d5f5824216d633b20))
* sign browsers in through the Worker, and drop Cloudflare Access ([8c7ccfe](https://github.com/andrewheberle/flarefs/commit/8c7ccfe45e83db43da4272d9275d21f76f36c447))
* sign the Windows binaries and publish the MSI in releases ([#333](https://github.com/andrewheberle/flarefs/issues/333)) ([e1b777f](https://github.com/andrewheberle/flarefs/commit/e1b777f90ae5940babaa6c9f1e4552f9d41bc629))


### Bug Fixes

* **client:** open a Windows mount only to the user who mounted it ([#305](https://github.com/andrewheberle/flarefs/issues/305)) ([eb5f6a2](https://github.com/andrewheberle/flarefs/commit/eb5f6a2cd833f3fbb18efe6041dec7ab41a37bcf))
* **client:** retry network failures when a mount starts ([#306](https://github.com/andrewheberle/flarefs/issues/306)) ([8afc747](https://github.com/andrewheberle/flarefs/commit/8afc7473be6c7fdff7ff54d85e95f7ba435d488c))
* **deps:** update module golang.org/x/sys to v0.51.0 ([#291](https://github.com/andrewheberle/flarefs/issues/291)) ([d87650d](https://github.com/andrewheberle/flarefs/commit/d87650de1530c3f9ca677ef0a48075dc403785af))
* **deps:** update module golang.org/x/term to v0.49.0 ([#327](https://github.com/andrewheberle/flarefs/issues/327)) ([aeb54ea](https://github.com/andrewheberle/flarefs/commit/aeb54ea37fcc50cb62e35fd5b01c36d07938b358))
* **deps:** update module golang.org/x/text to v0.45.0 ([#292](https://github.com/andrewheberle/flarefs/issues/292)) ([ddc1ed2](https://github.com/andrewheberle/flarefs/commit/ddc1ed2a075451544dd0db0f9adb843f97e4af51))
* fail at once when a chunk download fails its integrity check ([#307](https://github.com/andrewheberle/flarefs/issues/307)) ([9d92a42](https://github.com/andrewheberle/flarefs/commit/9d92a42b3b04777d9e77b82d6cdd5494a7b20fc6))

## [0.3.0](https://github.com/andrewheberle/flarefs/compare/v0.2.0...v0.3.0) (2026-12-09)


### Features

* **client:** find the user's folders on Windows from the process token ([#262](https://github.com/andrewheberle/flarefs/issues/262)) ([835c37e](https://github.com/andrewheberle/flarefs/commit/835c37ebd50ffaddaa0267bc174ddeee6bc870c0))
* **client:** write the log to a file with --log-file, rotated by size ([#263](https://github.com/andrewheberle/flarefs/issues/263)) ([9378ec0](https://github.com/andrewheberle/flarefs/commit/9378ec054a6da4e9dd94c03a6bede05e899322eb))
* expire earlier Generations on a schedule, and list and restore them ([#286](https://github.com/andrewheberle/flarefs/issues/286)) ([045e69b](https://github.com/andrewheberle/flarefs/commit/045e69b06ddb700599b75f980244d4a58955b9d2))
* **server:** capture Generation history, following the name ([#273](https://github.com/andrewheberle/flarefs/issues/273)) ([8ae479c](https://github.com/andrewheberle/flarefs/commit/8ae479cac9a72f311f1428adbd0f8d22b971befe))
* **server:** delete chunks unreferenced for 31 days, sweep objects without a row, and trim the changes log ([#274](https://github.com/andrewheberle/flarefs/issues/274)) ([551f42a](https://github.com/andrewheberle/flarefs/commit/551f42a55de13046f10bbbe184abd85268bdc5be))


### Bug Fixes

* **deps:** update dependency jose to v6.3.1 ([#279](https://github.com/andrewheberle/flarefs/issues/279)) ([e87d0a3](https://github.com/andrewheberle/flarefs/commit/e87d0a3f7807d6114ebb0015efa53445900b7a59))
* **deps:** update go toolchain directive to v1.27.5 ([#282](https://github.com/andrewheberle/flarefs/issues/282)) ([c3aa6e0](https://github.com/andrewheberle/flarefs/commit/c3aa6e09f5bb427e6bb5c34a46e6d6f8f63443e5))
* **deps:** update module github.com/coder/websocket to v1.8.16 ([#251](https://github.com/andrewheberle/flarefs/issues/251)) ([eef11b4](https://github.com/andrewheberle/flarefs/commit/eef11b4bbc28e2e272ec2b1f44f4a078406ca4a0))

## [0.2.0](https://github.com/andrewheberle/flarefs/compare/v0.1.0...v0.2.0) (2026-12-07)


### ⚠ BREAKING CHANGES

* a client from this release refuses to mount against an older server, which sends no cache key. Upgrade the server first.
* **server:** bind a master key from the Secrets Store as FLAREFS_MASTER_KEY before deploying, as server/README.md describes, and keep a copy outside Cloudflare. Without it, chunk uploads and downloads fail with 503.

### Features

* browse and download a Volume from the web ([#214](https://github.com/andrewheberle/flarefs/issues/214)) ([d800ab8](https://github.com/andrewheberle/flarefs/commit/d800ab8419e26437780be21f63ef378282f22860))
* **client:** keep file names out of logs unless --trace-names is given ([#234](https://github.com/andrewheberle/flarefs/issues/234)) ([ada48d3](https://github.com/andrewheberle/flarefs/commit/ada48d3439c37ee8729991d97006040d859bacc4))
* **client:** name the label exemplars carry their trace ID in ([#229](https://github.com/andrewheberle/flarefs/issues/229)) ([169e8b5](https://github.com/andrewheberle/flarefs/commit/169e8b5e7f2e7a712e3e9c6a8f10b93139b57970))
* **client:** seal the chunk cache with the Device's cache key ([#236](https://github.com/andrewheberle/flarefs/issues/236)) ([ab5f6dc](https://github.com/andrewheberle/flarefs/commit/ab5f6dc92ba27587b8cb2c3bc320925fc993a9e3))
* **client:** seal Working copies and their state with the Device's cache key ([#238](https://github.com/andrewheberle/flarefs/issues/238)) ([eba806c](https://github.com/andrewheberle/flarefs/commit/eba806c895f4b0d6f4985356a51cab804981087e))
* fence uploads, MissingChunks and Commit against chunks being garbage collected ([#216](https://github.com/andrewheberle/flarefs/issues/216)) ([52d2525](https://github.com/andrewheberle/flarefs/commit/52d2525456834b545870e9c1a491ee7887d14fb1))
* give each Device a cache key at Hello ([754e3a8](https://github.com/andrewheberle/flarefs/commit/754e3a85d8400dbd2157a5c3bb317c25210fd677))
* **server:** encrypt new chunks in R2 under keyed names ([baf9284](https://github.com/andrewheberle/flarefs/commit/baf92842a726af602e7d6c49ae891b3d93ec5d75))
* **server:** mark which chunks nothing references, reporting only ([#218](https://github.com/andrewheberle/flarefs/issues/218)) ([89cf510](https://github.com/andrewheberle/flarefs/commit/89cf510ed8ea80cff8ed0c7aa6f254cdbf0bbb27))
* **server:** migrate plaintext chunks to sealed objects after each garbage collection run ([#231](https://github.com/andrewheberle/flarefs/issues/231)) ([122afbb](https://github.com/andrewheberle/flarefs/commit/122afbb3c26029c7667ed8baaa90fd2419436c72))
* **server:** rotate the master key by re-wrapping Volume keys ([#230](https://github.com/andrewheberle/flarefs/issues/230)) ([e5537b2](https://github.com/andrewheberle/flarefs/commit/e5537b29e53091d6e8db6220fc2d32e42173c4ac))
* **web:** add the FlareFS logo and favicons ([#237](https://github.com/andrewheberle/flarefs/issues/237)) ([516ec25](https://github.com/andrewheberle/flarefs/commit/516ec25939e300b1a6c86f520497ea9799e5f694))


### Bug Fixes

* **client:** wait up to 3s for a device ID another mount is writing ([#239](https://github.com/andrewheberle/flarefs/issues/239)) ([de2078d](https://github.com/andrewheberle/flarefs/commit/de2078d8ab807820d65266df2ed6aa42a6da7efd))

## 0.1.0 (2026-12-06)


### Features

* **client:** check Windows Share modes against NTFS in CI ([f1d550f](https://github.com/andrewheberle/flarefs/commit/f1d550fcd23e578c32ab065b1a4a21fdc3cdfc13))
* **client:** export Prometheus metrics, opt in with --metrics-addr ([#141](https://github.com/andrewheberle/flarefs/issues/141)) ([68a528f](https://github.com/andrewheberle/flarefs/commit/68a528fa8bb7eeef56f3db1336c4e587254f41f7))
* **client:** let WinFsp cache file metadata for a second ([#173](https://github.com/andrewheberle/flarefs/issues/173)) ([504278e](https://github.com/andrewheberle/flarefs/commit/504278e60558d52b9326224bb2c5562af2b32d1e))
* **client:** mount a Volume on Windows with WinFsp ([#115](https://github.com/andrewheberle/flarefs/issues/115)) ([35f269e](https://github.com/andrewheberle/flarefs/commit/35f269e7b54a69475ae596dfe3f9d75f0686ebfc))
* **client:** mount a Volume read-only on Linux, with the metadata cache ([#94](https://github.com/andrewheberle/flarefs/issues/94)) ([b015c65](https://github.com/andrewheberle/flarefs/commit/b015c65c62e9d5b9f9257792acbb223db4f0d506))
* **client:** open a Session with the Volume, and reconnect after a drop ([#93](https://github.com/andrewheberle/flarefs/issues/93)) ([604c051](https://github.com/andrewheberle/flarefs/commit/604c0516d3dd1c06cb71e1b660d0ec7be4d8381f))
* **client:** open, create, rename and remove on Linux ([#96](https://github.com/andrewheberle/flarefs/issues/96)) ([4ada4b5](https://github.com/andrewheberle/flarefs/commit/4ada4b5b75a946089ba280113b840fbebbf5a2f8))
* **client:** open, delete and rename the Windows way in the volume layer ([#112](https://github.com/andrewheberle/flarefs/issues/112)) ([9692695](https://github.com/andrewheberle/flarefs/commit/9692695c69fa85185e9455a22a9b1bdecd52082f))
* **client:** print the version, and release binaries with GoReleaser ([#205](https://github.com/andrewheberle/flarefs/issues/205)) ([d923bef](https://github.com/andrewheberle/flarefs/commit/d923bef96f2b09ee7e60a68a1ee371322ec82b04))
* **client:** read file content, with an on-disk chunk cache ([#95](https://github.com/andrewheberle/flarefs/issues/95)) ([6d8bfe6](https://github.com/andrewheberle/flarefs/commit/6d8bfe681f0df608427a555957bbfe387862ebe2))
* **client:** record connection reuse and the Ray ID on chunk spans ([#159](https://github.com/andrewheberle/flarefs/issues/159)) ([3425422](https://github.com/andrewheberle/flarefs/commit/342542245134cbd0161289af32caaa2d2a25803e))
* **client:** register Handles again after a reconnect ([#109](https://github.com/andrewheberle/flarefs/issues/109)) ([d95db52](https://github.com/andrewheberle/flarefs/commit/d95db52f91562253646582b2a314de610fc85c3b))
* **client:** scaffold the Go client, with its CI ([#92](https://github.com/andrewheberle/flarefs/issues/92)) ([70ceca7](https://github.com/andrewheberle/flarefs/commit/70ceca7d7c2806c0c0e6e3e6e124fef8662d8ebc))
* **client:** send a Commit alongside the uploads of its chunks ([#171](https://github.com/andrewheberle/flarefs/issues/171)) ([1d86708](https://github.com/andrewheberle/flarefs/commit/1d86708515760dc54c9405aa50d462f0e95db6f6))
* **client:** send Windows change notifications, on a fork of go-winfsp ([#153](https://github.com/andrewheberle/flarefs/issues/153)) ([66a7ea6](https://github.com/andrewheberle/flarefs/commit/66a7ea6023bbed5e1add2946e747e0bb65b7f298))
* **client:** trace file system calls with OpenTelemetry, opt in ([#139](https://github.com/andrewheberle/flarefs/issues/139)) ([d8906df](https://github.com/andrewheberle/flarefs/commit/d8906df624897c71fd4b954041ba7344f72dc7ef))
* **client:** update the metadata cache from pushed entries ([539e5e5](https://github.com/andrewheberle/flarefs/commit/539e5e5d184bced2f942260bae4960277b200330))
* **client:** write files through Working copies, with Commits and Conflicted copies ([#98](https://github.com/andrewheberle/flarefs/issues/98)) ([50b3502](https://github.com/andrewheberle/flarefs/commit/50b3502da31325b3970adcaba5f52cf3569c34c1))
* **proto:** add Commit.await_chunks and HelloResult.holds_commits ([c50d138](https://github.com/andrewheberle/flarefs/commit/c50d13847e31fdc481b3705ea061e316e9fb46cf))
* **proto:** carry the creation time with a Commit ([89c7ad5](https://github.com/andrewheberle/flarefs/commit/89c7ad56872483b176a0b1410f3d01785c8b135e))
* **server:** add classic and POSIX deletes and renames ([d2702c9](https://github.com/andrewheberle/flarefs/commit/d2702c9987b87ed146dd98d935d7d2e0f9c7e79f))
* **server:** add MissingChunks, Commit and GetExtents, with packed extent pages ([#78](https://github.com/andrewheberle/flarefs/issues/78)) ([b6bfa4d](https://github.com/andrewheberle/flarefs/commit/b6bfa4dfb47bc487f8dd62285ef0a7d26b891525))
* **server:** add the chunk endpoints, with the edge cache ([#77](https://github.com/andrewheberle/flarefs/issues/77)) ([9df77b0](https://github.com/andrewheberle/flarefs/commit/9df77b024c5fb2ee4b542a3186d671edb9e14b3d))
* **server:** add the namespace: Lookup, ReadDir, Open and SetInfo ([#69](https://github.com/andrewheberle/flarefs/issues/69)) ([5995250](https://github.com/andrewheberle/flarefs/commit/599525013390611ec606dbcd2fae0567cb567e09))
* **server:** hold a Commit until its chunks are recorded ([c50d138](https://github.com/andrewheberle/flarefs/commit/c50d13847e31fdc481b3705ea061e316e9fb46cf))
* **server:** push each change to the other Sessions ([#72](https://github.com/andrewheberle/flarefs/issues/72)) ([ada6752](https://github.com/andrewheberle/flarefs/commit/ada6752b7469cb9b877d7e745bb454a08ada7939))
* **server:** push each change with the file's entry ([539e5e5](https://github.com/andrewheberle/flarefs/commit/539e5e5d184bced2f942260bae4960277b200330))
* **server:** refuse classic opens and deletes that would change a read-only file ([d2702c9](https://github.com/andrewheberle/flarefs/commit/d2702c9987b87ed146dd98d935d7d2e0f9c7e79f))
* **server:** register Handles at Open and check Share modes across Sessions ([#70](https://github.com/andrewheberle/flarefs/issues/70)) ([080b393](https://github.com/andrewheberle/flarefs/commit/080b39384e15fc8b4d8b20a6b9584dcc8dc96002))
* **server:** scaffold the Worker, the Volume object and the proto schema ([#66](https://github.com/andrewheberle/flarefs/issues/66)) ([f84f3a6](https://github.com/andrewheberle/flarefs/commit/f84f3a6c1ab78982dbd7757738f920ed55c26b5b))
* **server:** start Sessions with Hello and end them when the WebSocket closes ([#68](https://github.com/andrewheberle/flarefs/issues/68)) ([6b436ea](https://github.com/andrewheberle/flarefs/commit/6b436ead584174188a48cb4079605177a7404977))


### Bug Fixes

* **client:** commit from a snapshot, so reads and writes go on during uploads ([#133](https://github.com/andrewheberle/flarefs/issues/133)) ([7327a93](https://github.com/andrewheberle/flarefs/commit/7327a9374e2f46c24ee0f84988d9661ddd67a644))
* **client:** commit through the Handle a reconnect registered ([a8b2678](https://github.com/andrewheberle/flarefs/commit/a8b2678b98232410672cfb3ab0e8a3aa016f3cb9))
* **client:** drop a file from the cache when a Linux close removes it ([3b271f0](https://github.com/andrewheberle/flarefs/commit/3b271f0220c4c403e2c70fefde5e0acb4b5dfb28))
* **client:** finish a server call even when its file system call is interrupted ([#164](https://github.com/andrewheberle/flarefs/issues/164)) ([7c0e069](https://github.com/andrewheberle/flarefs/commit/7c0e0690aeebeb9d8b6fb24d1ba551381b237933))
* **client:** forget a file another Session marked once this Session's release removes it ([f1d550f](https://github.com/andrewheberle/flarefs/commit/f1d550fcd23e578c32ab065b1a4a21fdc3cdfc13))
* **client:** keep a last write time set on an open file on Linux ([89c7ad5](https://github.com/andrewheberle/flarefs/commit/89c7ad56872483b176a0b1410f3d01785c8b135e))
* **client:** keep file names out of error text unless --trace-names is given ([#196](https://github.com/andrewheberle/flarefs/issues/196)) ([f9c221a](https://github.com/andrewheberle/flarefs/commit/f9c221af3a05a13cb3cfd8715e2036669859efac))
* **client:** refuse reading a file that's Delete pending on Linux ([3b271f0](https://github.com/andrewheberle/flarefs/commit/3b271f0220c4c403e2c70fefde5e0acb4b5dfb28))
* **client:** retry chunk transfers for as long as the Session waits ([a8b2678](https://github.com/andrewheberle/flarefs/commit/a8b2678b98232410672cfb3ab0e8a3aa016f3cb9))
* **client:** ride out a network blip ([#200](https://github.com/andrewheberle/flarefs/issues/200)) ([69a7619](https://github.com/andrewheberle/flarefs/commit/69a7619cb61b057a12c2d7a380c1565721216628))
* **client:** save changes left by a crash as a Recovered copy ([#103](https://github.com/andrewheberle/flarefs/issues/103)) ([322a3dd](https://github.com/andrewheberle/flarefs/commit/322a3ddbca572f1a2db1dbe80b80faee56f08c34))
* **deps:** update module github.com/plakarkorp/go-cdc-chunkers to v2 ([#102](https://github.com/andrewheberle/flarefs/issues/102)) ([ecc7eac](https://github.com/andrewheberle/flarefs/commit/ecc7eac68c8d6cef214288ceaa7e38abaa2d3de5))
* **deps:** update module github.com/prometheus/common to v0.74.0 ([#143](https://github.com/andrewheberle/flarefs/issues/143)) ([338db50](https://github.com/andrewheberle/flarefs/commit/338db50d0c20e8e3ae76f07e8f07d101e4f707e5))
* **deps:** update module golang.org/x/sys to v0.50.0 ([#97](https://github.com/andrewheberle/flarefs/issues/97)) ([f236bcd](https://github.com/andrewheberle/flarefs/commit/f236bcd6d6b4c11e40c37630b9d1e0aabe60185e))
* **server:** tell clients not to cache chunk downloads ([#197](https://github.com/andrewheberle/flarefs/issues/197)) ([b58af0b](https://github.com/andrewheberle/flarefs/commit/b58af0b608fe3b2c5e248c8dd5cf95331376f712))


### Performance Improvements

* **client:** cut chunks at a 256 KiB average ([#108](https://github.com/andrewheberle/flarefs/issues/108)) ([d5f5919](https://github.com/andrewheberle/flarefs/commit/d5f591918e12ba23d97aef6fe5cc23c70dddc067))
* **client:** hold times set on a file with changes for its Commit, and send times on a clean file without waiting ([89c7ad5](https://github.com/andrewheberle/flarefs/commit/89c7ad56872483b176a0b1410f3d01785c8b135e))
* **client:** ramp readahead for sequential reads, keeping transfers for reads ([#198](https://github.com/andrewheberle/flarefs/issues/198)) ([817fe6e](https://github.com/andrewheberle/flarefs/commit/817fe6e8a47357d4ffa355c361a5fec65055a07c))
* **client:** release the Handle at Cleanup without waiting for the reply ([#149](https://github.com/andrewheberle/flarefs/issues/149)) ([234e1f8](https://github.com/andrewheberle/flarefs/commit/234e1f8257bbfc9b4d393faf7f07a717e37124f0))
* **client:** skip uploading chunks already seen in the Volume ([#151](https://github.com/andrewheberle/flarefs/issues/151)) ([f54dc33](https://github.com/andrewheberle/flarefs/commit/f54dc33fc7a0efec46a2d1e3b24050055ba4beb0))
* **server:** have the Volume's object write chunks to R2 ([#160](https://github.com/andrewheberle/flarefs/issues/160)) ([abe7f69](https://github.com/andrewheberle/flarefs/commit/abe7f69e84a1995e2e4b37f5e4ab63f5e472268b))
