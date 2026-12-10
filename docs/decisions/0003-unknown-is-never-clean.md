# 3. Unknown is never clean

Status: accepted, 2026-12-10

A generated file genstale should check but can't (unreadable, cut off, `.proto` or import not found, package that doesn't compile, a generator flag it doesn't know) is UNCHECKED, and any UNCHECKED file makes the exit code 3, with or without `-fail`. The other files still get a result. A package that doesn't type-check is refused even when the errors are in the generated file, because a cut-off or half-edited source file gives the same errors. Users who know a file can't be checked (its source lives in another repository) say so with `-skip`, and the skipped files are listed.
