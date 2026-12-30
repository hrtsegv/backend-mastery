# Backend Engineering Mastery

An advanced backend and systems engineering curriculum for an experienced Go engineer. Organized around engineering problems and mental models — internals, trade-offs, failure modes, scale, performance, operability — not around tools.

The curriculum is a Docusaurus site in `docs/` plus a set of Go projects in `projects/`.

- **Start here:** `docs/00-orientation/index.md`
- **Roadmap:** `docs/00-orientation/01-roadmap.md`
- **Projects:** `docs/00-orientation/03-projects.md`
- **Capstone:** `docs/00-orientation/05-capstone.md`
- **Authoring status:** `authoring/STATUS.md`
- **Instructions for AI sessions:** [AGENTS.md](AGENTS.md)
- **Repository context map:** [authoring/CONTEXT.md](authoring/CONTEXT.md)

## Reading the site

Published at <https://hrtsegv.github.io/backend-mastery/>. Every push to `main` that changes the site redeploys it through [the deploy workflow](.github/workflows/deploy-site.yml).

## Running the site

Requires Node ≥ 20 (Docusaurus 3.10).

```bash
npm ci
```

```bash
npm start
```

Production build (also validates every cross-reference):

```bash
npm run build
```

The search box needs the index that a build makes, so it doesn't work with `npm start`.
To try it: `npm run build && npm run serve`.

## Layout

```
docs/          curriculum content (00-orientation, 01–23 modules)
authoring/     status tracker, style guide, page templates
projects/      Go code for the projects (one module each)
notes/         private notes (git-ignored)
```

## Status

Modules 01–23 are complete, with runnable labs and a checkpoint each. The projects
are specified, and their directories are scaffolds for you to fill; the three large ones
of Module 22 come with test benches. Stages 1 and 2 have grand checkpoints; for
Stages 3 to 6, the checkpoints of their modules take that place.
See [authoring/STATUS.md](authoring/STATUS.md) for current status and next work.
