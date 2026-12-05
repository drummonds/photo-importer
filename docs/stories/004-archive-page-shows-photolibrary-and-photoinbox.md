# 004 — Archive page shows PhotoLibrary and PhotoInbox sizes (#24)

**Status:** in progress

## Why

The serve page says how much each store has still to archive but not how big
the archive already is, nor how much is sitting in the PhotoInbox. Without
those there is no way to see on the page that an archive run made the
PhotoLibrary grow.

## What changes

- `photo-importer serve` page: the PhotoLibrary and PhotoInbox rows each show
  the folder's size.

## Vocabulary

| Term | Meaning |
|---|---|
| Size | The sum of the sizes of the files beneath a folder, leaving out Synology's `@eaDir` metadata and `#recycle` |

## Acceptance

Measuring the PhotoLibrary takes tens of seconds, so sizes are measured in the
background: when the server starts and again after each archive run ends.

| Folder's size | Its row shows | Page |
|---|---|---|
| Being measured, never measured before | "measuring…" | Refreshes itself |
| Being measured again | The previous size | Refreshes itself |
| Measured | The size, e.g. 237.4 GB | |
| Could not be measured | "unknown" and the error | |
| Folder not configured | No size | |

## Out of scope

- File counts.
- Free space on the NAS volume.

## Decisions

none

## Done when

- [x] tests express the acceptance table and pass
- [x] changelog entry
- [ ] issue closed with a link to the release
