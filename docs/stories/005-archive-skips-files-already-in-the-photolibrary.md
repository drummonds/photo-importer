# 005 — Archive skips files already in the PhotoLibrary (#26)

**Status:** in progress
**Roadmap:** #4 — duplicate detection against an existing photo library

## Why

An archive run sends every unarchived store file to the NAS and only then
does PhotoPrism's import discover that some are already in the PhotoLibrary.
For the phone store that is up to 56 GB of transfer, much of it possibly for
nothing. PhotoPrism already holds the SHA-1 of every file it has indexed
(51,998 of them), and listing them takes four seconds.

## What changes

- `serve` archive runs: before staging, each pending file's SHA-1 is checked
  against the library index; files already there are recorded as archived
  without being sent.
- New config `nas.index_command`: a command run on the NAS that prints the
  library index. Leaving it unset keeps today's behaviour.
- The page's progress and result report how many files were already in the
  library.
- README documents the config and the check.

## Vocabulary

| Term | Meaning |
|---|---|
| Library index | The set of SHA-1 hashes of the files PhotoPrism has indexed in the PhotoLibrary |
| Index command | The command run on the NAS whose output holds the library index: every 40-digit hex word in it is taken as a SHA-1 |
| Already in the library | A store file whose SHA-1 is in the library index |

## Acceptance

| Index command | Pending file's SHA-1 | Outcome of an archive run |
|---|---|---|
| Not configured | — | Staged and imported as before; no file is hashed |
| Succeeds | In the library index | Not staged; recorded as archived; counted as already in the library |
| Succeeds | Not in the index | Staged and imported as before |
| Succeeds, but its output holds no hash | — | The run stops with an error before anything is staged or recorded |
| Fails | — | The run stops with the error before anything is staged or recorded |

The library index is fetched once per run. Files are checked a batch at a
time, so a cancelled run keeps what it has recorded so far.

## Out of scope

- Our own hash database (SHA-512 or otherwise).
- Remembering local hashes between runs.
- Detecting duplicates between stores before either has been archived:
  PhotoPrism's import still catches those.

## Decisions

none

## Done when

- [x] tests express the acceptance table and pass
- [x] README updated
- [x] changelog entry
- [ ] issue closed with a link to the release
