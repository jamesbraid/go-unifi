# Release notes

`<tag>.md` here is the hand-written part of that release's notes. The release
workflow puts it at the top of the GitHub release, above the generated API,
wire and validator diffs, so it must be merged before the tag is pushed.

A release that breaks the Go API cannot publish without one. The diffs list
what moved; the note says why, and what a caller should do instead.

Write for someone upgrading: what changed, why, and what to do about it.
