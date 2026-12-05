# 006 — Stores exclude files from archiving by pattern (#28)

**Status:** in progress

## Why

A store holds more than photographs worth keeping: WhatsApp downloads,
screenshots, screen recordings. An archive run sends all of it to the
PhotoLibrary, where it buries the family pictures.

## What changes

- Config: each store takes an `exclude` list of patterns.
- `serve` archive runs never stage an excluded file; the page shows how many
  files each store's patterns filtered.
- README documents the patterns.

## Vocabulary

| Term | Meaning |
|---|---|
| Exclude pattern | A shell-style glob (`*`, `?`, `[0-9]`) naming files a store keeps out of the archive |
| Filtered | A media file in a store that matches one of its exclude patterns |

## Acceptance

| Pattern | Example | Filters |
|---|---|---|
| Without a slash | `*-WA[0-9]*` | Media files whose name matches, in any folder |
| Ending in a slash | `Screenshots/` | Every media file beneath a folder whose name matches, at any depth |
| Malformed | `[` | Nothing: `serve` refuses to start and names the pattern |

| Media file | Outcome |
|---|---|
| Filtered | Not counted as media, archived or to archive; counted as filtered; never staged |
| Filtered, but archived by an earlier run | Counted as filtered only; nothing is undone in the PhotoLibrary |
| Not filtered | As before |

## Out of scope

- Removing already-archived files from the PhotoLibrary (story 007).
- Telling good pictures from bad by their content.
- Patterns with a slash in the middle (a path below the store).

## Decisions

none

## Done when

- [x] tests express the acceptance tables and pass
- [x] README updated
- [x] changelog entry
- [ ] issue closed with a link to the release
