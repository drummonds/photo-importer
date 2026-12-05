# 009 — Store numbers that add up (#34)

**Status:** in progress

## Why

The serve page gives each store four counts — filtered, media, archived, to
archive — without saying what they mean or how they relate. They do not add
up to anything visible, so there is no way to check that every file in the
store is accounted for.

## What changes

- `serve` Archive page: each store is a panel that starts from the number of
  files in the store and accounts for every one, with a line saying what each
  number means.

## Vocabulary

| Number | Meaning |
|---|---|
| Files | Every regular file beneath the store, dotfiles and dot folders included |
| Not media | Files that are not photos or videos by extension, and any dotfile or file beneath a dot folder. Never archived |
| Filtered | Photos and videos matching one of the store's exclude patterns. Never archived |
| Media | Photos and videos that should be in the PhotoLibrary |
| Archived | Media the archive record holds: an archive run saw PhotoPrism take the file, or found it already in the library |
| To archive | Media not yet in the archive record |

## Acceptance

For every store, always:

| Sum | |
|---|---|
| Files | = Not media + Filtered + Media |
| Media | = Archived + To archive |

| File in the store | Counted as |
|---|---|
| `Camera/a.jpg`, in the archive record | Archived |
| `Camera/b.jpg`, not in the record | To archive |
| `IMG-20240219-WA0017.jpg` with exclude `*-WA[0-9]*` | Filtered |
| `notes.txt` | Not media |
| `.nomedia`, `.hidden.jpg`, `CozyMag/.cache/x.jpg` | Not media |

The panel shows all six numbers laid out as those two sums, and the size
still to archive.

## Out of scope

- Splitting Archived into "sent" and "already in the library": the archive
  record does not keep which.
- Totals across stores.

## Decisions

none

## Done when

- [x] tests express the acceptance tables and pass
- [x] changelog entry
- [ ] issue closed with a link to the release
