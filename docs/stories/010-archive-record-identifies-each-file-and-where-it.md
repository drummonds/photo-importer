# 010 — Archive record identifies each file and where it is in the library (#36)

Status: accepted

## Why

The archive record says only "store/path was taken by an import". It cannot
say which file that was once the source is renamed, nor where the file now
sits in the PhotoLibrary, so "archived" is a belief rather than something
checked. Deleting a source copy (story to follow: `delete_source`) needs the
checked version.

## Vocabulary

| Term | Meaning |
|---|---|
| Archive record | `archived.txt`: one line per store file an archive run has dealt with |
| Identity | the file's SHA-1, as PhotoPrism's index uses |
| Source | the store name and the path below the store |
| Library path | where PhotoPrism filed the file, relative to the PhotoLibrary |
| Verified | a record line with a library path: the file's SHA-1 was found in the library index |

## Record line

Tab-separated: `store/path`, SHA-1, library path, time recorded (RFC 3339).
A line holding only `store/path` (written before this story) is still read:
archived, not verified. A later line for the same source replaces an earlier one.

## Rules

| File in a run | Library index after its batch | Recorded as |
|---|---|---|
| SHA-1 already in the index | – | verified, with that library path; not sent |
| sent, gone from staging | holds its SHA-1 | verified, with the library path |
| sent, gone from staging | does not hold its SHA-1 | archived with SHA-1, not verified |
| sent, still in staging | – | not recorded |
| recorded earlier, not verified, source file still there | holds its SHA-1 | verified (a run re-checks these first) |
| recorded earlier, not verified, source file gone | – | left as it is |
| no `index_command` configured | – | archived with SHA-1, never verified |

## Acceptance

- [ ] record lines carry identity, source, library path and time
- [ ] old one-field lines load as archived, not verified
- [ ] a run verifies sent files against a fresh index after each batch
- [ ] a run first verifies the store's earlier unverified lines
- [ ] the store panel splits Archived into verified and not verified
- [ ] a store with nothing to send but unverified lines offers a Verify button
- [ ] README and changelog fragment
