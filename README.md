# Backend Engineering Mastery

An advanced, incrementally built backend and systems engineering curriculum for an experienced Go engineer. Organized around engineering problems and mental models — internals, trade-offs, failure modes, scale, performance, operability — not around tools.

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

Requires Node ≥ 20 (Docusaurus 3.10). With nvm-windows: `nvm use 24.19.0`.

```bash
npm install
```

```bash
npm start
```

Production build (also validates every cross-reference):

```bash
npm run build
```

## Layout

```
docs/          curriculum content (00-orientation, 01–23 modules)
authoring/     status tracker, style guide, page templates
projects/      Go code for the projects (one module each)
notes/         private notes (git-ignored)
```

## Status

Orientation is reviewed; Modules 01–19 are drafted with runnable labs and checkpoints,
and Stages 1 and 2 with their grand checkpoints. Module 20 · System Design is written in
three parts, and the first two (15 of 24 chapters) are there.
Standalone projects are learner scaffolds. The grand checkpoints of Stages 3 to 6 follow
after Module 23.
See [authoring/STATUS.md](authoring/STATUS.md) for current status and next work.
