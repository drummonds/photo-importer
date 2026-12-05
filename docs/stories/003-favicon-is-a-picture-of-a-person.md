# 003 — Favicon is a picture of a person (#22)

**Status:** in progress

## Why

The serve and edit pages show lofigui's stock favicon, so their browser tabs
look like every other lofigui tool. The tool is about pictures of people.

## What changes

- `photo-importer serve` and `photo-importer edit` pages: the favicon is an
  SVG of a person (head and shoulders).

## Acceptance

| Request, on either page's server | Outcome |
|---|---|
| The page | Links `/favicon.svg` as its icon |
| `GET /favicon.svg` | The person SVG, `image/svg+xml` |
| `GET /favicon.ico` (what browsers ask for unprompted) | The same SVG, `image/svg+xml` |

## Out of scope

- A raster `.ico` for browsers that cannot show SVG favicons.

## Decisions

none

## Done when

- [x] tests express the acceptance table and pass
- [x] changelog entry
- [ ] issue closed with a link to the release
