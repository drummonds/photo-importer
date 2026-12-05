# 001 — PhotoInbox cleanup removes junk-only folders (#18)

**Status:** in progress

## Why

The PhotoInbox on the NAS (`/volume1/PhotoInbox`, PhotoPrism's import folder)
is where photos will be staged for PhotoPrism to file into the PhotoLibrary.
PhotoPrism's import moves the photos out and leaves the folders behind, each
still holding thumbnail caches. Of 708 folders, 638 hold nothing else, so the
inbox no longer shows what is actually waiting.

## What changes

- New command `photo-importer photoinbox cleanup [--apply] [--yes]`: a dry run
  by default; `--apply` deletes the junk and removes the folders after asking.
- New config section `nas` (`ssh`, `ssh_port`, `photo_inbox`). The NAS is
  reached over ssh; nothing is mounted.
- README documents the command, the config and the junk list.

## Vocabulary

| Term | Meaning |
|---|---|
| PhotoInbox | The NAS folder PhotoPrism imports from |
| Junk | `Thumbs.db`, `ZbThumbnail.info`, `*.ini`, `*.dxo`, `*.ptn` (any case), and Synology's `@eaDir` folder |
| Junk-only folder | A folder with no file beneath it other than junk |

## Acceptance

| Folder holds, at any depth | Outcome on `--apply` |
|---|---|
| Nothing | Folder removed |
| Only junk files | Junk deleted, folder removed |
| Only an `@eaDir` | `@eaDir` deleted, folder removed |
| Only junk-only folders | Whole tree removed |
| Any other file (photo, pdf, …) directly | Folder, its junk and its `@eaDir` all kept |
| A junk-only folder beside one with a photo | First removed; second and the parent kept |
| It is the PhotoInbox root | Never removed |
| It is `#recycle` at the root | Never listed, never touched |

Without `--apply` nothing on the NAS changes: the command reports the folders,
the junk file count and the bytes it would free.

## Out of scope

- Junk beside photos in a folder that is kept.
- Non-photo leftovers (pdf, cpt, wav …): they keep their folder.
- Staging photos into the PhotoInbox and running PhotoPrism's import.

## Decisions

none

## Done when

- [x] tests express the acceptance table and pass
- [x] README updated
- [x] changelog entry
- [ ] issue closed with a link to the release
