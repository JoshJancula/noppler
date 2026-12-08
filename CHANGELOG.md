# Changelog

## [1.1.0](https://github.com/JoshJancula/noppler/compare/v1.0.0...v1.1.0) (2026-12-08)


### Added

* **redact:** blur or box faces in video ([609979d](https://github.com/JoshJancula/noppler/commit/609979dc406b897ce5351477986fbc7138607fb1))
* **scrub:** show GPS positions on a map, with the nearest town and address ([2bdd08d](https://github.com/JoshJancula/noppler/commit/2bdd08d0f518ae5d9ea23eb6e2cc6ace9f5391c9))

## [1.0.0](https://github.com/JoshJancula/noppler/compare/v0.1.0...v1.0.0) (2026-12-06)


### Added

* **destroy:** replace the quiet bins under speech in auto ([812cb90](https://github.com/JoshJancula/noppler/commit/812cb904ce22aca52081c3445c89f4bec146e4fa))
* **i18n:** add German, Spanish, French, Polish, Portuguese, Russian and Ukrainian ([a361f51](https://github.com/JoshJancula/noppler/commit/a361f51dd5cca65d6695119aad23b067c7579fd4))
* **i18n:** plurals, locale formatting and translated desktop errors ([d7d40a1](https://github.com/JoshJancula/noppler/commit/d7d40a18582ef6485ac1541c1b863fa83411364e))
* **logs:** call the formatted log view Pretty ([ff9018a](https://github.com/JoshJancula/noppler/commit/ff9018a26de805408c72a3cfdc667dba43311c52))
* **logs:** move the Pretty/Raw switch to the right of the search box ([359097d](https://github.com/JoshJancula/noppler/commit/359097dba7574137a8a0d8b6c54af5c01704cf23))
* **logs:** readable log view with a raw toggle ([8413c27](https://github.com/JoshJancula/noppler/commit/8413c2723f0bf5a75012d161adc55dc383059cab))
* **redact:** add blur, box opacity, and preview controls ([4c41870](https://github.com/JoshJancula/noppler/commit/4c418707744c0aefb152b776f82df1b5db4a3da0))
* **redact:** cloak faces and check recognition before saving ([99b449a](https://github.com/JoshJancula/noppler/commit/99b449a1f6491c390b0cdf360ac626ec1ac214a8))
* **redact:** cover faces in photos with reviewed black boxes ([24af1b7](https://github.com/JoshJancula/noppler/commit/24af1b7ec8161323f9f7fd453239d7f2e240ce93))


### Fixed

* **dsp:** remove the other harmonics of a pass found on one line ([19745eb](https://github.com/JoshJancula/noppler/commit/19745eba568d82e2bc58400b5861d8d284b36dfb))
* **logs:** keep the search box width steady while typing ([3fa7ad7](https://github.com/JoshJancula/noppler/commit/3fa7ad72c9b9b8ad8b48d7abc8327d5020236524))

## 0.1.0 (2026-12-03)


### Added

* add CLI, ffmpeg pipeline, metadata scrub and desktop service ([da95673](https://github.com/JoshJancula/noppler/commit/da956732f4b34a8fc87f2200504086f71b2f734a))
* **desktop:** add Wails desktop app and Angular UI ([cb89445](https://github.com/JoshJancula/noppler/commit/cb894455543794e20cd5f337634f7d6d5c06badd))
* **dsp:** add auto destroy strategy and harden pass removal ([96fa621](https://github.com/JoshJancula/noppler/commit/96fa621d37f6dd80d74c67bc56ad3a28983a3859))
* **dsp:** add pure-Go strip, destroy and analyze audio processing ([8af05f5](https://github.com/JoshJancula/noppler/commit/8af05f5f9b7c52a7d6448c89050ce6252652ce05))
* **ffmpeg:** use bundled or PATH ffmpeg before falling back to Docker ([5edbb61](https://github.com/JoshJancula/noppler/commit/5edbb618af2bff494481134af89ee6e83278679b))
* new logo with a no-airplane mark ([9b93f5a](https://github.com/JoshJancula/noppler/commit/9b93f5a7df79b11c429503f7a85787ae49af2713))
* release archives with bundled ffmpeg and one-line installers ([e79402c](https://github.com/JoshJancula/noppler/commit/e79402ce8ad4659c4479e1d7e310ba4642d8d93f))


### Fixed

* **cli:** check required flags before opening the log file ([33e46be](https://github.com/JoshJancula/noppler/commit/33e46be47b9c7a1ac99f900476d07b308dc14d9e))
* **cli:** close the log file when a command fails ([aee711e](https://github.com/JoshJancula/noppler/commit/aee711eec9c3f9ca3769b239e74438b641d51f87))
* **dsp:** pass all attacker-matrix scenes and add a quick test target ([72ef640](https://github.com/JoshJancula/noppler/commit/72ef640d57ff5fc239002c7fc54a00ca42ae5381))
* **dsp:** stop noise analysis on clips too short to frame ([510c8fa](https://github.com/JoshJancula/noppler/commit/510c8faaf3143cd70fbbc4c6676d43b5ea8a2353))
* **history:** give entries random IDs so quick adds cannot collide ([74b884e](https://github.com/JoshJancula/noppler/commit/74b884e2d6469329e05082e149e455d28a7a2459))
