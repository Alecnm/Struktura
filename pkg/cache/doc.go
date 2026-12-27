// Package cache provides a filesystem-backed store for parsed tag results keyed
// on per-file identity and versioning signals.
//
// DiskStore persists entries as gob files and writes through a temp-file rename
// pattern for atomic updates. Interrupted writes may leave orphaned *.gob.tmp
// files; this does not affect correctness and cleanup can be handled by a
// future maintenance pass.
package cache
