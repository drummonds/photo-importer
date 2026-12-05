# 007 — Move WhatsApp images out of the PhotoLibrary for review (#29)

**Status:** proposed

## Why

Earlier imports put about 6,400 WhatsApp files into the PhotoLibrary
(PhotoPrism files whose original name is `IMG-…-WA0001` or `VID-…-WA0001`
style; 5,286 are filed under 2022, 5,630 are jpegs and about 800 are videos).
Most are not worth keeping — forwarded pictures, logos, screenshots — but
some are: phone shots of gravestones, family albums, shared family pictures.
They crowd searches, people and the picture frame.

## What changes

- A command that moves the library's WhatsApp-origin files to a quarantine
  folder on the NAS outside the PhotoLibrary, keeping a list of where each
  came from, and has PhotoPrism drop them from its index.
- A way to look over the quarantine and send keepers back.

## Acceptance

To be settled before building. Open questions:

| Question | |
|---|---|
| How are WhatsApp-origin files found? | PhotoPrism's `original:*WA0*` search finds 6,436 today |
| Where is the quarantine? | A NAS folder outside `/volume1/PhotoLibrary` |
| How are keepers reviewed and returned? | |
| Are video thumbnails (`.mp4.jpg`) and sidecars moved with their file? | |
| Can content tell good from bad (gravestones, albums and shared family pictures against screenshots and company logos)? | PhotoPrism labels or a vision model; a later story |

## Out of scope

- Keeping new WhatsApp files out of the archive (story 006).

## Decisions

Decided 2026-12-05: filtered files are moved out of the library rather than
flagged as archived inside PhotoPrism.

## Done when

- [ ] acceptance settled
- [ ] tests express the acceptance table and pass
- [ ] changelog entry
- [ ] issue closed with a link to the release
