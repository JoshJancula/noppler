---
name: docs-standards
description: >-
  The quality bar for Noppler documentation and code comments: plain natural
  wording, only what a reader needs, claims checked against the code,
  clickable paths, and diagrams that earn their place. Use when writing or
  editing README.md, CONTRIBUTING.md, anything in docs/, package doc comments,
  code comments, or agent skills.
globs:
  - "**/*.md"
  - "docs/**"
---

# Documentation standards

Docs are read by people trying to get something done. Every sentence should
help them do it. If a sentence would not be missed, delete it.

## Where docs go

- `README.md`: end users. What Noppler is, how to install it, first use.
- `CONTRIBUTING.md`: building, testing, layout and conventions.
- `docs/`: guides. `how-it-works.md` explains the processing for users;
  `architecture.md` explains how the code runs for contributors.
- Package doc comments: what the package is for, in two or three sentences.
- Status, plans, test evidence and handoffs go in the ignored
  `local/planning/`, never in public docs.

Before adding a new file, check whether one of these already covers it.

## Write the way people talk

Read every heading and sentence aloud. If a colleague would not say it that
way, rewrite it.

| Avoid | Write |
|-------|-------|
| Processing one file | Processing a file |
| An intro paragraph that restates the diagram below it | Let the diagram open the section |
| A legend explaining box shapes, or "This is how X fits together" | Nothing |
| The Angular app collects intent | The Angular app sends the user's choices to Go |
| Band step | Rework the frequency band |
| Points that are easy to miss | Worth knowing |
| Owns | What it does |

- Use everyday words. Do not invent terms; if the code has a name for
  something, use it in backticks, otherwise describe it plainly.
- Short sentences, active voice, present tense.
- No slogans, no scene-setting openers, no summaries of what a section is
  about to say, no sentences that explain the document itself.
- Test each sentence: does it tell the reader something about the code they
  could not see from the diagram, table or heading next to it? If not, cut
  it.
- No emoji anywhere.
- The product is Noppler, capitalized, in prose, headings, UI copy and
  diagram labels. Lowercase `noppler` only for the command, paths, the Go
  module, file names and image names, always in backticks in docs.
- Follow `noppler-privacy` for claims: say what Noppler disrupts, never that
  output is undetectable or safe.

## Only what the reader needs

- Architecture docs explain how things run: the flow of a call, which
  package owns what, where processes and containers start, ordering that
  matters. A feature that is one package call (scrub, logs, history) gets a
  row in a table, not its own section.
- Do not restate code. Point at it and explain what the code cannot say:
  why an order matters, what is easy to get wrong, what a value means.
- Cut sections that are how-to lists or that only repeat other docs. Link to
  the other doc instead.
- Prefer one good table or list over several paragraphs.
- No filler about the obvious. Cut sentences that describe the UI flow
  ("you review every face before saving", "click Save to save"), restate
  what any app does, reassure, or market. A feature blurb says what the
  feature does and what it is for, nothing else. If a reader would think
  "obviously", the sentence goes.
- Never list the languages the app supports, in docs, commit messages, PR
  titles or release notes. Say "i18n" or "translations" if it must be
  mentioned at all.
- Use the term people actually say, not a coined or hyphenated variant:
  "facial recognition software", not "face-recognition software". When
  unsure, write the phrase a non-technical person would type into a search
  box.

## Accurate

- Check every claim against the code before writing it: function names,
  ordering, defaults, file names, error names. Read the code; do not
  describe it from memory.
- Name real functions and files so a reader can find them.
- Keep how a tool is launched (Docker today) in the one section that
  explains it. Elsewhere describe behaviour that stays true however
  Noppler is installed.
- When code changes, update the docs that describe it in the same change.

## Links

- Make every repository path clickable with a relative link, code-formatted:
  ``[`internal/cli`](../internal/cli)``. Paths are relative to the doc's own
  folder.
- Link files in tables (``[`fine.go`](../internal/dsp/fine.go)``); leave
  function names as plain code.
- Script and file names that point at a real path in the repo get the same
  treatment, including same-directory basenames in inventory tables. Write
  ``[`package-release.sh`](package-release.sh)``, not bare
  `` `package-release.sh` ``. Link other real paths named in the row the same
  way (workflows, sibling docs). Skip names that are not paths (commands,
  flags, image tags, conceptual labels).
- Check that every link resolves before handing off.

## Diagrams

Add a diagram only when it shows something text cannot show as quickly.
Use Mermaid so GitHub renders it.

- Flowchart: which components talk to which.
- Sequence diagram: the order of calls in one operation.
- Table, not a flowchart: ordered stages, especially when two modes run
  the same stages in a different order.
- Give different kinds of things different shapes: rounded for what users
  run, double-edged for adapters between layers, plain for packages,
  cylinders for external systems. Do not add a legend or a labelled
  grouping box; the shapes and names speak for themselves.
- Keep labels to a name or two words. File paths belong in the table below,
  where they can be links; GitHub does not allow links inside Mermaid.
- Do not let a diagram turn into a long chain of boxes. If it does, it
  should be a table or a numbered list.

## Code comments

- Comment only intent that the code does not show: why, constraints,
  surprising behaviour. Do not narrate what the next line does.
- Go doc comments start with the name they document and say what it does
  or returns.
- A package doc comment says what the package is for and, if useful, where
  to read more.

## Before handing off

1. Read the doc top to bottom as a newcomer. Is anything unclear, padded or
   oddly worded?
2. Every claim checked against the code.
3. Every path linked, every link resolves.
4. Diagrams render (paste into the GitHub preview or mermaid.live) and use
   shapes consistently.
5. Every sentence passes the cut test above.
6. No emoji, no overclaiming, nothing that belongs in `local/planning/`.
