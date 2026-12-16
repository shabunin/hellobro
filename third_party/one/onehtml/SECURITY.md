# Security policy

## Reporting a vulnerability

Please report security problems privately, not in a public issue. Use GitHub's
private vulnerability reporting on this repository ("Security" tab, "Report a
vulnerability").

Include the input that triggers the problem (a few bytes of HTML, a selector, a
stylesheet or an edit file is usually enough), the version, and what you saw:
a crash, a hang, unbounded memory use, or output that differs from what a
browser would build.

We will acknowledge the report, work on a fix with you, and publish an advisory
with the fix.

## What counts

onehtml is built to take hostile input. These are bugs we want to hear about:

- a panic, an out-of-memory condition or a run time that grows faster than the
  input on any bytes given to the parser, the selector compiler, the stylesheet
  parser, the edit-file reader, the accessibility tree or the checker, with
  the default limits;
- a limit that does not hold;
- `Rewrite` producing bytes that differ from the input outside the edited
  ranges, or reporting an edit as applied when it was not;
- the library reading a file, fetching a URL or running script.

## Supported versions

The latest 1.x release receives fixes.
