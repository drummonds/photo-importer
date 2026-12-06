# 011 — Capture times by camera for a store (#37)

Status: accepted

## Why

A store that covers one event holds photos from many cameras, and some
cameras' clocks are wrong (a phone dated 2073, an export that stamped every
photo with the same second). PhotoPrism files by capture time, so those must
be seen, and then corrected, before the store is archived. This story makes
them visible; correcting them is the next one.

## Vocabulary

| Term | Meaning |
|---|---|
| Camera | the make and model a file's metadata names; files with neither are "unknown camera", videos are "video" with their extension |
| Capture time | EXIF DateTimeOriginal (else DateTime) as the camera wrote it, a wall-clock time; for a video the container's creation time, which is UTC |
| UTC offset | EXIF OffsetTimeOriginal, e.g. `+02:00`; many cameras write none |
| GPS time | EXIF GPS date and time stamps, UTC, set from the satellites rather than the camera clock |

## Page

`/times?store=NAME`, linked from each store panel: one row per camera, most
files first, with file count, first and last capture time, UTC offsets and
flags. It reads every media file of the store that is not filtered.

## Flags

| A camera's files | Flag |
|---|---|
| some have no capture time | `N undated` |
| a capture time is later than now | `dated in the future` |
| two or more, all at the same second | `all at the same second` |
| a photo camera, some with no UTC offset | `no UTC offset` |
| an offset that is not the store's commonest | `offset differs from the store's +02:00` |
| GPS time more than a day from the capture time | `GPS time disagrees: <GPS date>` |
| none of the above | no flag |

## Acceptance

- [ ] capture time, offset, camera and GPS time read from JPEG EXIF
- [ ] creation time read from MP4 and MOV
- [ ] table groups by camera and flags per the rules
- [ ] page per store, linked from the panel
- [ ] README and changelog fragment
