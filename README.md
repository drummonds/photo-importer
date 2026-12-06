# photo-importer

A small Go CLI that pulls photos from an Android phone (mounted via MTP/gvfs)
to a local directory using `rsync`. Replaces a manual GRSYNC step in the
photo workflow and provides post-sync hooks for further processing.

## What it does

1. Auto-detects an MTP-mounted Android device under `/run/user/$UID/gvfs/`.
2. Verifies the device is reachable via `adb devices` (warning only).
3. Walks the source itself (with live progress) and reports total files
   seen, manifest skips, and how many are new.
4. Hands the new files to `rsync` via `--files-from` so it doesn't re-walk
   the slow MTP mount.
7. Before scanning, deletes from the phone any photos you removed in the
   editor (`photo-importer edit`), after telling you how many and asking.
5. Records every transferred file in a manifest at
   `~/.local/state/photo-importer/transferred.txt`. Subsequent runs skip
   anything in the manifest, so files you've sorted/moved out of the
   destination won't be re-pulled.
6. Runs any configured post-sync hook commands.

## Install

```sh
go install git.bytestone.uk/hum3/photo-importer@latest
```

Later, `photo-importer self update` reinstalls the latest release.

## Usage

```sh
photo-importer doctor              # check MTP mount, adb, destination
photo-importer config init         # write default ~/.config/photo-importer/config.yaml
photo-importer sync                # do the transfer
photo-importer sync --dry-run      # preview without copying
photo-importer sync --no-manifest  # ignore the transferred-files manifest for one run
photo-importer sync --yes          # delete queued photos from the phone without asking
photo-importer edit                # web editor over the destination at http://127.0.0.1:1340/
photo-importer edit --open         # ... and open it in the browser
photo-importer deletions           # list photos queued for deletion from the phone
photo-importer deletions clear     # forget the queue (photos stay on the phone)
photo-importer manifest path       # print the manifest file path
photo-importer manifest clear      # forget what's been transferred

photo-importer dedupe              # dry-run: find byte-identical duplicates
photo-importer dedupe --apply      # actually delete (asks for confirmation)
photo-importer dedupe --root=DIR   # scan somewhere other than the destination

photo-importer timings             # show the last 10 sync runs
photo-importer timings path        # print the timings file path
photo-importer timings clear       # forget recorded timings

photo-importer serve               # archive page at http://127.0.0.1:1341/
photo-importer serve --open        # ... and open it in the browser

photo-importer photoinbox cleanup          # dry-run: list junk-only folders in the NAS PhotoInbox
photo-importer photoinbox cleanup --apply  # delete their junk and remove them (asks; --yes skips)
```

With no arguments, `photo-importer` runs `sync`.

## Config

`~/.config/photo-importer/config.yaml`:

```yaml
# Optional. If empty, the first MTP mount under /run/user/$UID/gvfs/ is used.
source: ""

# Subpath under the MTP mount (or under `source` if set).
sub_path: "Internal storage/DCIM"

# Destination directory on the local filesystem.
destination: "/home/hum3/Samsung/Internal storage/DCIM"

# Extra rsync arguments appended to the defaults.
rsync_args: []

# Commands run after a successful sync. Each runs via `sh -c` with these
# env vars exported:
#   PHOTO_IMPORTER_SOURCE
#   PHOTO_IMPORTER_DEST
#   PHOTO_IMPORTER_FILES_TRANSFERRED
post_sync:
  - 'echo "sync complete: $PHOTO_IMPORTER_FILES_TRANSFERRED files into $PHOTO_IMPORTER_DEST"'

# Local folders of photos that `serve` can archive. When omitted, the
# destination above is the only store, named "phone".
stores:
  - name: phone
    path: "/home/hum3/Samsung/Internal storage/DCIM"
    # Optional. Files matching any pattern are never archived. A pattern
    # without a slash matches file names in any folder; one ending in a slash
    # matches everything beneath folders of that name. Globs: * ? [0-9].
    exclude:
      - "*-WA[0-9]*"      # WhatsApp downloads
      - "Screenshots/"

# The NAS holding the photo archive, reached over ssh with key login.
# Needed by `serve` and the `photoinbox` commands.
nas:
  ssh: "user@nas"
  ssh_port: 22
  # The folder PhotoPrism imports from.
  photo_inbox: "/volume1/PhotoInbox"
  # The originals PhotoPrism indexes. Shown by `serve`; never written directly.
  photo_library: "/volume1/PhotoLibrary"
  # Run on the NAS, in photo_inbox, after each batch is staged in its
  # photo-importer/ folder. It must move the staged files into the library.
  import_command: "/usr/local/bin/docker exec photoprism photoprism mv /photoprism/import/photo-importer"
  # Optional. Run on the NAS at the start of an archive run and after each
  # batch; every 40-digit hex word it prints is taken as the SHA-1 of a file in
  # the library, and a line "path;mime type;size;SHA-1" also gives its library
  # path. Store files with those hashes are recorded without being sent.
  index_command: "/usr/local/bin/docker exec photoprism photoprism find -c -n 10000000"
```

## Archiving into the PhotoLibrary

`photo-importer serve` (or `task serve` from source) opens a page that shows
where the PhotoLibrary is and, for each store, how many media files it holds,
how many are archived and how many are still to archive. Each store's panel
accounts for every file: files in the store, less those that are not photos or
videos, less those filtered by the store's `exclude` patterns, leaves the media
for the PhotoLibrary, which is split into archived and to archive. It also shows the
size of the PhotoLibrary and of the PhotoInbox (file sizes summed, leaving out
`@eaDir` and `#recycle`), measured in the background at start and after each
run. **Archive** on a
store then, in batches of up to 200 files or 2 GiB:

1. when `index_command` is set, hashes the batch's files (SHA-1) and sets
   aside those PhotoPrism has already indexed: they are recorded as archived
   and never sent;
2. rsyncs the rest over ssh into `photo_inbox/photo-importer/<store>/`;
3. runs `import_command` on the NAS — PhotoPrism moves the files into the
   library as `yyyy/mm/yyyymmdd_hhmmss_HASH.ext`, skips duplicates and
   indexes them;
4. records every file that has left staging in the archive record,
   `~/.local/state/photo-importer/archived.txt`.

Each record line is tab-separated: the source (`store/path`), the SHA-1 of
what was sent, the path PhotoPrism filed it at below the PhotoLibrary, when the
line was written, and the store file's SHA-1 when a corrected copy was sent
(see capture times below). A file is **verified** when its line has a library path,
that is, when its SHA-1 was found in the index. A file the import took but the
index does not list is archived, not verified, as is every file when
`index_command` is unset. Lines written by earlier versions hold only the
source; a run checks a store's unverified lines against the index before it
sends anything, and a store with nothing left to send offers **Verify**
instead of Archive. A later line for the same source replaces an earlier one.

A file the import leaves in staging is not recorded and is offered again next
time. A failure or **Cancel** stops the run; finished batches stay recorded,
so the next run carries on from there. Cancel takes effect on this machine at
once, but an import already started on the NAS runs to its end. Store files
are never deleted. Only one run happens at a time.

### Capture times by camera

**Capture times** on a store opens a table of its media files by camera: the
file count, the first and last capture time and the UTC offsets each camera
wrote. It is there to catch wrong clocks before a store is archived, because
PhotoPrism files by capture time. A camera is flagged when some of its files
are undated, a time lies in the future, all its files share one second (an
export stamped them), it wrote no UTC offset, its offset is not the store's
commonest, or the GPS time is more than a day from the capture time. Times
come from JPEG EXIF and from the movie header of MP4 and MOV files; other
formats count as undated files of an unknown camera.

The page opens with the **event window**: when the event the store covers
started and finished. It is estimated from the files (the 2nd to 98th
percentile of the capture times of photos from cameras with no flag) until you
set it. A photo camera with more than half of its dated photos outside the
window is flagged `N of M outside the event`; a few stray shots before or
after are not.

The table is also a gate. Each flagged camera needs a decision, made on that
page and kept in `~/.local/state/photo-importer/capture-decisions.json`, and
until every flagged camera of a store has one the store cannot be archived:
its panel shows how many cameras are left to decide in place of **Archive**.

| Decision | Meaning | What an archive run sends |
|---|---|---|
| accept | the times are right as written, or cannot be bettered | the store files |
| shift | the clock was wrong by a fixed amount; you give the real time of the camera's first photo | corrected copies, each time moved by that amount |
| spread | the times were lost; you give a start time and a step in seconds | corrected copies, timed in file-name order from the start |

The form of a flagged camera with no decision starts filled in with a
suggestion, which does nothing until saved: spread from the event start, a
minute apart, when all its photos share one second; shift its first photo to
the event start when it is dated in the future or outside the event; accept
otherwise. Put in the real time where you know it.

A camera's name in the table opens its photos: thumbnails in file-name order
(the order a spread uses), each with its capture time and, once the camera has
a shift or spread decision, the time it will be sent with. A thumbnail opens
the file itself. Use it to see what a camera shot and to line its pictures up
with another camera's before deciding.

A corrected copy is the JPEG with its EXIF times overwritten in place, so it
has the same length and the same image data; the store file is never changed.
A UTC offset given with a shift or spread replaces an offset the file already
holds, but none is added to a file without one. Undated files and videos are
sent as they are whatever the decision. The archive record holds the SHA-1 of
what was sent and, in a fifth field, the SHA-1 of the store file a corrected
copy was made from, so the original stays identifiable.

## PhotoInbox cleanup

PhotoPrism's import moves photos out of the PhotoInbox and leaves their
folders behind, still holding thumbnail caches. `photoinbox cleanup` removes
every folder with nothing beneath it but junk:

| Junk | |
|---|---|
| `Thumbs.db`, `ZbThumbnail.info` | by name, any case |
| `*.ini`, `*.dxo`, `*.ptn` | by extension, any case |
| `@eaDir` | Synology's metadata folder |

A folder holding any other file is kept, junk and all. The PhotoInbox itself
and its `#recycle` are never touched. Deletion on the NAS is permanent: it
does not go through the recycle bin.

The same cleanup is on the `serve` page under **PhotoInbox cleanup**: it lists
the removable folders, and its button removes exactly what was listed.

## MTP mount acquisition

On GNOME the phone is mounted by gvfs on plug-in and is used as is. On KDE,
`kiod6` (its `kmtpd` module) claims the MTP interface first, so Dolphin can
browse the phone while gvfs cannot mount it. `sync` and `doctor` resolve
this themselves:

| gvfs mount present | MTP volume listed by `gio` | `gio mount` result | `kiod6` running | outcome |
|---|---|---|---|---|
| yes | - | - | - | use it |
| no | no | - | - | error: connect phone in file-transfer mode |
| no | yes | ok | - | use the new mount |
| no | yes | device busy | yes | `kquitapp6 kiod6`, retry, use the mount |
| no | yes | device busy | no | error naming the busy device |
| no | yes | other error | - | that error |

`kiod6` restarts on demand; a line on stderr says when it was quit.

## Editor and deletion queue

`photo-importer edit` serves a local web editor over the destination
tree (lofigui: plain HTML forms, no JavaScript). Browse a directory as a
thumbnail grid, newest first, tick the photos you don't want and press
**Delete selected**. Each deletion:

1. queues the destination-relative path in
   `~/.local/state/photo-importer/deletion-queue.txt`, then
2. removes the local file.

The queue is written first so a photo deleted locally can never silently
survive on the phone. The next `sync` reports how many queued photos are
still on the phone and asks before deleting them (`--yes` skips the
prompt; `--dry-run` only reports). Deleted and already-absent entries are
removed from the queue; failed deletions stay queued for the next run.

| queue entry | on phone | sync action | queue afterwards |
|---|---|---|---|
| any | - | `--dry-run`: report only | unchanged |
| present | yes | ask; on yes `rm` from phone | removed |
| present | yes | ask; on no skip | kept |
| present | yes | `rm` fails | kept, warning |
| absent | no | nothing to do | removed |

Thumbnails (256 px, EXIF orientation applied) are cached under
`~/.cache/photo-importer/thumbs/`; the first view of a page of 50 MP
photos takes a few seconds, later views are instant. Videos show a
placeholder tile; **open** shows the original in a new tab.

## Dedupe

`dedupe` finds byte-identical duplicate files anywhere under the
destination tree. It's intended for cleaning up artifacts of botched
rsync runs (e.g. a `DCIM/DCIM/...` subtree that mirrors `DCIM/...`).

For each duplicate set the canonical keeper is the shallowest path
(tie-broken lexicographically). Default is dry-run; `--apply` deletes
after a y/N prompt (`--yes` skips the prompt). Empty directories are
removed afterwards unless `--rm-empty=false`.

Files are first grouped by size — only files sharing a size with
another file are hashed (SHA-256), so most of a 100 GB tree is read
once at most.

## Live ETA + timings history

Each successful (or failed) sync is appended to a JSONL file at
`$XDG_STATE_HOME/photo-importer/timings.jsonl`, capped at the most
recent 10 runs. One JSON object per line; trivial to parse with `jq`:

```sh
jq -r '"\(.start) — \(.duration_ms/1000)s — seen=\(.files_seen)"' \
   ~/.local/state/photo-importer/timings.jsonl
```

Each Run records the start/end times, success flag, files seen vs
transferred, and a per-phase breakdown in milliseconds:
`load_manifest`, `scan_source`, `rsync`, `update_manifest`, `hooks`.

During every sync, a `[eta]` line is printed to stderr every 10
seconds while a phase is in progress. It uses the average phase
durations from past runs to estimate remaining time. With no history
yet (first run), the banner shows elapsed time only.

```
[eta] phase=rsync  phase-elapsed=20s  total-elapsed=22s  remaining=~3m40s total (~3m20s in current phase)  next-update=10s
```

## Workflow

- Connect phone with a data USB cable
- On the phone: notification → "USB controlled by this device" → "Use USB
  for: Transferring files"
- `photo-importer doctor` to confirm the mount appeared
- `photo-importer sync`

## Links

- Source: https://git.bytestone.uk/hum3/photo-importer
- Mirror: https://github.com/drummonds/photo-importer
