# 002 — serve archives photo stores into the PhotoLibrary (#20)

**Status:** in progress

## Why

`sync` gets photos off the phone into a folder on the laptop and there they
stop: nothing moves them into the PhotoLibrary on the NAS that PhotoPrism
works from, so the library has had nothing new since February 2024. Other
folders of photos (camera cards, old copies) have the same problem.

## What changes

- New command `photo-importer serve [--addr] [--open]` and `task serve`: a
  local web page that shows where the PhotoLibrary is, lists each store with
  how much of it is not yet archived, and archives a store on request.
- New config: `stores` (name and path; defaults to the sync destination),
  `nas.photo_library` and `nas.import_command`.
- New state file `archived.txt` beside the transfer manifest: the archive
  record.
- README documents the command, the config and the flow.

## Vocabulary

| Term | Meaning |
|---|---|
| Store | A local folder of photos with a name, e.g. the sync destination |
| PhotoLibrary | The folder on the NAS holding the originals PhotoPrism indexes |
| PhotoInbox | The folder on the NAS PhotoPrism imports from |
| Staging | `photo-importer/<store>/` inside the PhotoInbox, where files wait for import |
| Import command | The command run on the NAS that files staged photos into the PhotoLibrary (PhotoPrism's `mv`) |
| Archive record | The list of store files known to have been taken by an import |
| Archive (verb) | Stage a store's unarchived media in batches, run the import command after each, record what it took |

## Flow

```d2
direction: right
store: Store (laptop)
staging: Staging\nPhotoInbox/photo-importer/<store>
library: PhotoLibrary\nyyyy/mm/…
record: Archive record
store -> staging: rsync a batch over ssh
staging -> library: import command\n(PhotoPrism mv; skips duplicates)
staging -> record: files gone from staging
```

## Acceptance

Which store files are archived:

| Store file | In archive record | Outcome of an archive run |
|---|---|---|
| Media (jpg, jpeg, png, gif, heic, heif, webp, tif, tiff, dng, cr2, nef, arw, mp4, mov, avi, 3gp) | No | Staged, keeping its path below the store |
| Media | Yes | Not staged; counted as archived |
| Anything else, a dotfile, or anything under a dot folder | — | Ignored, not counted |

What a batch records:

| Import command | Staged file afterwards | Outcome |
|---|---|---|
| Succeeds | Gone from staging | Recorded as archived |
| Succeeds | Still in staging | Not recorded; reported as left in staging; offered again on the next run |
| Fails | — | Nothing from the batch recorded; the run stops with the error; earlier batches stay recorded |
| Not reached: run cancelled | — | Earlier batches stay recorded |

The page:

| State | Page shows |
|---|---|
| Always | PhotoLibrary and PhotoInbox locations; each store's path, media count, archived count, count and size still to archive |
| `nas` not fully configured | What to set; no archive button |
| Idle, store has files to archive | An archive button for that store |
| A run in progress | Progress (files archived of total, left in staging), a cancel button, no archive buttons; the page refreshes itself |
| A run finished | Its result or error, until the next run starts |

Only one run at a time: a second request while one runs is refused.

## Out of scope

- Deleting archived files from the store or the phone.
- Choosing individual photos or folders to archive; a run takes the whole store.
- Albums and people (next story).
- Detecting that the PhotoLibrary already holds a file before sending it:
  PhotoPrism's import skips duplicates.

## Decisions

Staging keeps each file's path below the store rather than being flat, so
equal names in different folders cannot collide. PhotoPrism renames on import
either way.

## Done when

- [x] tests express the acceptance tables and pass
- [x] README updated
- [x] changelog entry
- [ ] issue closed with a link to the release
