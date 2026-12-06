# 008 — PhotoInbox cleanup from the serve page (#32)

**Status:** in progress

## Why

`photo-importer photoinbox cleanup` removes the junk-only folders PhotoPrism's
import leaves behind, but only from the command line. Archiving is driven from
the serve page, so the tidy-up after it should be there too.

## What changes

- `serve` page: a menu with **Archive** and **PhotoInbox cleanup**.
- New page `/cleanup`: lists the junk-only folders, and removes them on request.

## Acceptance

Junk and junk-only folders are as story 001 defines them.

| State | The cleanup page shows |
|---|---|
| `nas.ssh` or `nas.photo_inbox` not set | What to set; no remove button |
| The PhotoInbox cannot be listed | The error; no remove button |
| No junk-only folders | That there are none; no remove button |
| Junk-only folders | The topmost folder of each removable tree, the folder and junk file counts and the size; that removal is permanent; a remove button |

| Request to remove | Outcome |
|---|---|
| After the page listed folders | Exactly the listed folders and junk are removed; the result is shown; the PhotoInbox is measured again |
| With nothing listed since the last removal | Nothing is removed; back to the cleanup page |
| While an archive run is in progress | Refused |
| Removal fails part-way | The error is shown |

## Out of scope

- Choosing which junk-only folders to remove.
- Cleaning the PhotoLibrary.

## Decisions

none

## Done when

- [x] tests express the acceptance tables and pass
- [x] README updated
- [x] changelog entry
- [ ] issue closed with a link to the release
