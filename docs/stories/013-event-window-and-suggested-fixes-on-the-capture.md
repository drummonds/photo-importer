# 013 — Event window and suggested fixes on the capture times page (#42)

Status: accepted

## Why

A store that covers one event should have all its photos inside the event.
The capture times page should start from when the event was, show which
cameras fall outside it, and propose a fix for each failing camera, so that
the decision is a correction to a suggestion and not a blank form.

## Vocabulary

| Term | Meaning |
|---|---|
| Event window | the start and finish of the event a store covers |
| Estimate | the window worked out from the files: the 2nd to 98th percentile of the capture times of photos from cameras with no flag |
| Set window | a start and finish you give; it replaces the estimate until cleared |
| Outside | a dated photo whose capture time is before the start or after the finish |
| Suggestion | the decision the page proposes for a flagged camera; it does nothing until saved |

## Outside flag

| A photo camera's dated files | Flag |
|---|---|
| more than half outside the window | `N of M outside the event` |
| half or fewer outside | none: stray shots before or after do not mean a wrong clock |
| no window (no unflagged camera and none set) | none |

Videos are not tested: their times are UTC, the window is local.

## Suggestion

| Flagged camera | Suggested decision |
|---|---|
| two or more photos, all at the same second | spread from the event start, one minute apart |
| dated in the future, or flagged outside the event | shift so its first photo is at the event start |
| any other flag only (undated, UTC offset, GPS) | accept |
| no event window | accept |

## Acceptance

- [x] the page opens with the event window, saying whether it is estimated or set
- [x] the window can be set and cleared
- [x] cameras mostly outside the window are flagged and so held by the gate
- [x] each undecided flagged camera's form is filled in with the suggestion, marked as such
- [x] README and changelog fragment
