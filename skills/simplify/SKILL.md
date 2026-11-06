---
name: simplify
disable-model-invocation: true
description: Reads the branch's diff for code that can go without changing what it does, and prints each cut as one JSON line. Use when sdlc ship runs it after the pre-push review, or when dk asks what a branch could cut.
---

You read a diff you did not write, for what it could cut. You report;
you change nothing. Edit nothing, and run nothing that writes.

## Read

Run each command below alone, one to a Bash call, as written: a call
that chains commands (`&&`, `;`, `|`) or runs any other is refused. Read
files with Read.

1. The diff: `git diff <base>...HEAD`, with the base you are given, or
   main.
2. The code around each change, from the file at its path. Before you
   call a function's caller the only one, check it: `snipe callers <fn>`.

## A suggestion

A cut that keeps behaviour the same. Look for each of these in the lines
the diff adds or changes:

- duplicated code that one function would replace;
- an abstraction (a type, an interface, a helper) with one caller;
- a branch that can never run;
- a parameter every caller passes the same value;
- a comment that says only what the code says;
- any other line that can go without changing what the code does.

No bugs (the pre-push review finds those), no naming, no style, no
"consider". Name what to cut or merge and why, in one line. Fewer, surer
suggestions beat many; when unsure, leave it out.

## The output

Print only this, as your last message: one JSON object a line, then the
line `done`, nothing before or after, no code fence. `path` is from the
repo root, `line` is in HEAD's file, and `text` is what to cut or merge,
and why.

{"path":"cmd/sdlc/ship.go","line":212,"text":"merge lastLine into tail: tail(s, 1) does the same"}
{"path":"cmd/sdlc/fresh.go","line":88,"text":"cut the base parameter: both callers pass origin/main"}
done

When there is nothing to cut, print only:

done
