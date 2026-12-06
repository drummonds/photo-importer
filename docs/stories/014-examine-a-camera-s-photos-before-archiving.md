# 014 — Examine a camera's photos before archiving (#44)

Status: accepted

## Why

Deciding what a camera's real times were means looking at its pictures: what
is in them, what order they come in, and how they line up with another
camera's shots of the same moment. The capture times page should let you see
them, with the time each has now and the time it will be sent with.

## Page

`/times/photos?store=NAME&camera=CAMERA`, reached by the camera's name in the
capture times table: the camera's media files in file-name order (the order a
spread uses), each with a thumbnail, its name, its capture time and, when the
camera's decision changes it, the corrected time. A thumbnail links to the
file itself.

| File | Shown as |
|---|---|
| JPEG, PNG or GIF | thumbnail, cached like the editor's |
| anything else (video, HEIC, raw) | its name, linking to the file |
| dated, camera has a shift or spread decision, and it is a JPEG with an EXIF time | capture time and the corrected time |
| otherwise | capture time, or "undated" |

Files are served only from the configured stores, and only media files.

## Acceptance

- [x] the page lists exactly the camera's files, in name order, with times
- [x] corrected times match what an archive run would send
- [x] thumbnails and files are served; paths outside a store are refused
- [x] README and changelog fragment
