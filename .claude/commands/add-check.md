Add this to what genstale checks: $ARGUMENTS

1. Show what the generator does first: add edits to `tests/oracle_test.go` (and the generator to `scripts/oracle.sh`, pinned) that change the source, and see which ones change the generated file when regenerated.
2. Add the check in its own file, reporting differences in terms of the source, and refusing (UNCHECKED) whatever it can't read.
3. Add unit tests in `genstale_test.go`, and integration tests in `tests/integration_test.go` for the empty, garbage, cut-off and error-output versions of every new input.
4. Run `make oracle`: genstale must report stale exactly when regenerating changes the file, or the gap must be listed with its outcome.
5. Add it to the README table and to `CHANGELOG.md`, then run `make test`.
