# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

## [0.8.0] - 2026-12-06

- The `serve` page has a menu with a **PhotoInbox cleanup** page: it lists the junk-only folders in the PhotoInbox and removes exactly those listed on request. Cleanup is refused while an archive run is in progress. The `serve` Archive page shows each store as a panel that accounts for every file: files in the store, less those that are not photos or videos, less those filtered by exclude patterns, leaves the media for the PhotoLibrary, split into archived and to archive. Each number says what it means. The archive record (`archived.txt`) now holds, for each file, its SHA-1, the store and path it came from, the path PhotoPrism filed it at and when. A file is **verified** when its SHA-1 is found in the library index, which an archive run now re-reads after each batch; each store panel splits Archived into verified and not verified, and a store with nothing to send offers **Verify** for lines written by earlier versions. `index_command` lines of the form `path;mime type;size;SHA-1` supply the library path. Each store panel on the `serve` page has a **Capture times** button: a table of the store's media files by camera with the file count, first and last capture time, UTC offsets and flags for clocks that look wrong (undated, in the future, all at one second, no or unusual UTC offset, GPS time disagreeing). Times are read from JPEG EXIF and MP4/MOV movie headers. The capture times page is now a gate: each flagged camera of a store needs a decision (accept, shift or spread) before the store can be archived. Shift and spread send corrected copies whose EXIF times are rewritten in place; store files are never changed, and the archive record keeps the SHA-1 of the original beside that of the copy sent. Decisions are kept in `capture-decisions.json` in the state folder. The capture times page opens with the event window (estimated from the photos of cameras with no flag, or set by you), flags cameras with most of their photos outside it, and fills each undecided camera's form with a suggested decision. A camera's name on the capture times page opens its photos: thumbnails in file-name order with each file's capture time and the time its camera's decision will send it with, so the pictures can be examined before a store is archived.

### Added

- The `serve` page has a menu with a **PhotoInbox cleanup** page: it lists the junk-only folders in the PhotoInbox and removes exactly those listed on request. Cleanup is refused while an archive run is in progress. (#32)
- Each store panel on the `serve` page has a **Capture times** button: a table of the store's media files by camera with the file count, first and last capture time, UTC offsets and flags for clocks that look wrong (undated, in the future, all at one second, no or unusual UTC offset, GPS time disagreeing). Times are read from JPEG EXIF and MP4/MOV movie headers. (#37)
- The capture times page is now a gate: each flagged camera of a store needs a decision (accept, shift or spread) before the store can be archived. Shift and spread send corrected copies whose EXIF times are rewritten in place; store files are never changed, and the archive record keeps the SHA-1 of the original beside that of the copy sent. Decisions are kept in `capture-decisions.json` in the state folder. (#40)
- The capture times page opens with the event window (estimated from the photos of cameras with no flag, or set by you), flags cameras with most of their photos outside it, and fills each undecided camera's form with a suggested decision. (#42)
- A camera's name on the capture times page opens its photos: thumbnails in file-name order with each file's capture time and the time its camera's decision will send it with, so the pictures can be examined before a store is archived. (#44)

### Changed

- The `serve` Archive page shows each store as a panel that accounts for every file: files in the store, less those that are not photos or videos, less those filtered by exclude patterns, leaves the media for the PhotoLibrary, split into archived and to archive. Each number says what it means. (#34)
- The archive record (`archived.txt`) now holds, for each file, its SHA-1, the store and path it came from, the path PhotoPrism filed it at and when. A file is **verified** when its SHA-1 is found in the library index, which an archive run now re-reads after each batch; each store panel splits Archived into verified and not verified, and a store with nothing to send offers **Verify** for lines written by earlier versions. `index_command` lines of the form `path;mime type;size;SHA-1` supply the library path. (#36)

## [0.7.0] - 2026-12-05

- The `serve` page shows the size of the PhotoLibrary and of the PhotoInbox, measured in the background when it starts and after each archive run. Archive runs skip files already in the PhotoLibrary: with the new `nas.index_command` set (PhotoPrism `find`), each pending file's SHA-1 is checked against PhotoPrism's index before staging, and files already there are recorded as archived without being sent. The page reports how many. Stores take an `exclude` list of patterns (`*-WA[0-9]*` for file names, `Screenshots/` for folders): matching files are never archived, and the `serve` page shows how many each store filtered.

### Added

- The `serve` page shows the size of the PhotoLibrary and of the PhotoInbox, measured in the background when it starts and after each archive run. (#24)
- Archive runs skip files already in the PhotoLibrary: with the new `nas.index_command` set (PhotoPrism `find`), each pending file's SHA-1 is checked against PhotoPrism's index before staging, and files already there are recorded as archived without being sent. The page reports how many. (#26)
- Stores take an `exclude` list of patterns (`*-WA[0-9]*` for file names, `Screenshots/` for folders): matching files are never archived, and the `serve` page shows how many each store filtered. (#28)

## [0.6.0] - 2026-12-05

- The `serve` and `edit` pages use a favicon of a person (head and shoulders) in place of the stock lofigui one.

### Changed

- The `serve` and `edit` pages use a favicon of a person (head and shoulders) in place of the stock lofigui one. (#22)

## [0.5.0] - 2026-12-05

- `photo-importer serve` (and `task serve`): a local page showing where the PhotoLibrary is and how much of each store is not yet archived, with an Archive button that stages a store's unarchived media in the NAS PhotoInbox in batches and runs the configured import command (PhotoPrism `mv`) after each. Archived files are recorded in `archived.txt`. New config: `stores`, `nas.photo_library`, `nas.import_command`.

### Added

- `photo-importer serve` (and `task serve`): a local page showing where the PhotoLibrary is and how much of each store is not yet archived, with an Archive button that stages a store's unarchived media in the NAS PhotoInbox in batches and runs the configured import command (PhotoPrism `mv`) after each. Archived files are recorded in `archived.txt`. New config: `stores`, `nas.photo_library`, `nas.import_command`. (#20)

## [0.4.0] - 2026-12-05

- `photo-importer photoinbox cleanup`: lists the folders in the NAS PhotoInbox that hold nothing but thumbnail caches (`Thumbs.db`, `ZbThumbnail.info`, `*.ini`, `*.dxo`, `*.ptn`, `@eaDir`); `--apply` deletes that junk and removes the folders after asking (`--yes` skips the prompt). The NAS is reached over ssh, set in the new `nas` config section.

### Added

- `photo-importer photoinbox cleanup`: lists the folders in the NAS PhotoInbox that hold nothing but thumbnail caches (`Thumbs.db`, `ZbThumbnail.info`, `*.ini`, `*.dxo`, `*.ptn`, `@eaDir`); `--apply` deletes that junk and removes the folders after asking (`--yes` skips the prompt). The NAS is reached over ssh, set in the new `nas` config section. (#18)

## [0.3.0] - 2026-10-23

 - `photo-importer edit`: a local web editor over the destination; tick photos and delete them. Deletions are queued and removed from the phone on the next `sync` after it reports the count and asks (`--yes` skips the prompt). `deletions list|path|clear` inspects the queue.

### Added

- `photo-importer edit`: a local web editor over the destination; tick photos and delete them. Deletions are queued and removed from the phone on the next `sync` after it reports the count and asks (`--yes` skips the prompt). `deletions list|path|clear` inspects the queue. (#15)

## [0.2.0] - 2026-10-23

 - On KDE, `sync` and `doctor` acquire the MTP mount themselves: when gvfs lists the phone as a volume but kiod6's kmtpd holds the device, they quit kiod6 (it restarts on demand) and mount via `gio`. GNOME's plug-in gvfs mount is used as before.

### Added

- On KDE, `sync` and `doctor` acquire the MTP mount themselves: when gvfs lists the phone as a volume but kiod6's kmtpd holds the device, they quit kiod6 (it restarts on demand) and mount via `gio`. GNOME's plug-in gvfs mount is used as before. (#12)

## [0.1.0] - 2026-10-23

 - `self update` subcommand reinstalls the latest release from the Go module proxy; project adopts task-plus conventions (golangci-lint in `check`, Go 1.27.3, goreleaser for Forgejo, roadmap as issues, code level 1).

### Added

- Initial implementation: MTP auto-detection, rsync wrapper, post-sync hooks.
  - Subcommands: `sync`, `doctor`, `config init|path`, `manifest path|clear`, `version`.
  - Pre-sync source walk with live progress: prints total files seen, how many are already in the manifest, and how many are new.
  - Manifest of transferred files at `$XDG_STATE_HOME/photo-importer/transferred.txt`; subsequent syncs skip anything listed via rsync `--files-from`. `--no-manifest` opts out for a single run.
  - Post-sync hooks also receive `PHOTO_IMPORTER_FILES_TRANSFERRED`.
  - `dedupe` subcommand: walks the destination, identifies byte-identical duplicate files (size-grouping then SHA-256), and proposes to delete all but the shallowest copy. Dry-run by default; `--apply` deletes after confirmation, `--rm-empty` cleans up emptied directories.
  - Per-run timings recorded as JSONL at `$XDG_STATE_HOME/photo-importer/timings.jsonl` (capped at the most recent 10 runs): start/end times, success flag, file counts, and a per-phase ms breakdown for `load_manifest`, `scan_source`, `rsync`, `update_manifest`, `hooks`.
  - During sync, an `[eta]` banner is printed to stderr every 10 seconds with the current phase, elapsed time, and predicted remaining time derived from history.
  - `timings` subcommand: `show` (default) prints a table of the last 10 runs; `path` and `clear` are also available. (#7)
- `self update` subcommand reinstalls the latest release from the Go module proxy; project adopts task-plus conventions (golangci-lint in `check`, Go 1.27.3, goreleaser for Forgejo, roadmap as issues, code level 1). (#8)

