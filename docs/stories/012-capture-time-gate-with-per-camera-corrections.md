# 012 — Capture-time gate with per-camera corrections before archiving (#40)

Status: accepted

## Why

PhotoPrism files and orders photos by capture time, so a camera with a wrong
clock must be put right before its photos are archived, not after. The capture
times table (story 011) shows which cameras look wrong; this story makes it a
gate. Every flagged camera needs a decision, and until each has one the store
cannot be archived.

## Vocabulary

| Term | Meaning |
|---|---|
| Flagged camera | a row of the store's capture times table with at least one flag |
| Decision | what to do about one camera of one store: accept, shift or spread |
| Accept | the times are right as written (or cannot be bettered); send the files as they are |
| Shift | the clock was wrong by a fixed amount: every capture time moves by it. Entered as the real time of the camera's first photo |
| Spread | the times were lost (an export stamped them): files get new times in file-name order, from a start time at a fixed step |
| Gate | open when every flagged camera of the store has a decision |
| Corrected copy | a copy of a JPEG with its EXIF capture time rewritten; the store file is never changed |

Decisions are kept in `~/.local/state/photo-importer/capture-decisions.json`.

## Gate

| Store's flagged cameras | Archive |
|---|---|
| none | allowed |
| all have a decision | allowed |
| one or more without a decision | refused; the panel links to the capture times page instead of offering Archive |

Verify is never gated: it sends nothing.

## What an archive run sends

| Camera's decision | File | Sent |
|---|---|---|
| none (camera not flagged) or accept | any | the store file |
| shift | JPEG with an EXIF capture time | corrected copy: time moved by the shift |
| spread | JPEG with an EXIF capture time | corrected copy: start + n × step, n its place among the camera's such files by name |
| shift or spread | undated, or not a JPEG | the store file |
| shift or spread, with a UTC offset given | JPEG whose EXIF has an offset | corrected copy also carries the given offset |
| shift or spread, with a UTC offset given | JPEG whose EXIF has no offset | time corrected; no offset is added |

The corrected copy keeps the file's length: EXIF times are fixed-width text
overwritten in place, with no re-encoding. The archive record holds the SHA-1
of what was sent, so a corrected file is verified like any other.

## Acceptance

- [x] decisions are entered and changed on the capture times page and survive a restart
- [x] the table shows each decision and the corrected first and last time
- [x] the gate refuses Archive while a flagged camera has no decision
- [x] shift and spread send corrected copies; store files are untouched
- [x] README and changelog fragment
