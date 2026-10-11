# Backend Engineering Mastery — session guide

This is an advanced Go-first backend and systems curriculum for an experienced
production engineer: a Docusaurus book plus runnable experiments and learner
projects. Teach reasoning about internals, trade-offs, failure, scale, performance,
and operability. The learner already knows backend fundamentals and Go syntax;
use active work rather than long stretches of passive reading.

## Start with a small context

1. Read this file, then [authoring/CONTEXT.md](authoring/CONTEXT.md) for the repository
   map and known pitfalls.
2. Read the **Modules** and **Next up** sections of
   [authoring/STATUS.md](authoring/STATUS.md). Read its session log only for the
   module or historical finding relevant to the task.
3. Open the target module's `index.md` and the specific chapters or lab packages
   needed for the user's request. Search before reading whole directories.

Use this file for session rules, the [roadmap](docs/00-orientation/01-roadmap.md)
for curriculum architecture, and the [style guide](authoring/STYLE_GUIDE.md) for
detailed authoring requirements. The current user request governs the session.
There is no need to reread the entire book at every startup.

## Working rules

- **One module per iteration, at most.** Write complete chapters in order, review
  the module, update its trackers, verify it, then stop. The tracker lists possible
  next work; it does not authorize starting a module during an unrelated task.
- For curriculum changes, read [authoring/STYLE_GUIDE.md](authoring/STYLE_GUIDE.md)
  and the applicable [template](authoring/templates/). Use failure-first openings,
  predict-first prompts, experiments, exercises, and reflection. Architecture
  chapters need “What breaks this design?”; checkpoint solutions follow an
  attempt-first prompt and are collapsed.
- Tag non-obvious claims: **[Guaranteed]**, **[Implementation detail]** (name the
  version), **[Common practice]**, **[Approximation]**. Verify technical claims
  against primary sources. Measure experiment output and name the environment;
  never invent numbers or compare absolute timings from different machines.
- Project pages specify and guide what the learner builds. The existing standalone
  project modules are scaffolds, not unfinished authoring work to implement
  without a request. Follow [projects/README.md](projects/README.md) for code work.
- Preserve deliberately flawed teaching examples; read their comments and chapter
  before treating a test failure or race report as a regression.
- The author maintains knowledge-map structure; **only the learner marks mastery,
  completed projects, and progress**. Private `notes/` contents are ignored and
  are not startup context unless the user asks to use them.

## Navigation and verification

- Curriculum: `docs/00-orientation/` and `docs/01-…/` through `docs/23-…/`.
  Authoring notes and templates: `authoring/`. Experiments:
  `projects/labs/<NN-module>/<experiment>/`. Standalone projects:
  `projects/<name>/`, each with its own `go.mod`; workspace: `projects/go.work`.
- Site: Docusaurus **3.10.2**, React 19, MDX 3, Mermaid; Node **>=20**.
  From the repository root: `npm ci` to install the locked dependencies,
  `npm start` to develop, `npm run build` for rendered-content and link validation,
  `npm run typecheck` for TypeScript/config changes. Check the actual command's
  exit status; broken-anchor warnings also need attention.
- Go: `projects/go.work` currently requires **1.26.6**. Run checks from the
  affected module, e.g. from `projects/labs/`:
  `go test -race ./06-go-production/...` and `go vet ./06-go-production/...`.
  From `projects/`, explicitly name modules (`./labs/...`, `./flagsvc/...`);
  the workspace root is not itself a module. Use targeted checks: some labs
  intentionally fail under `-race` or special build tags (see the context map).
- For Markdown outside `docs/`, check local links and `git diff --check`;
  a site rebuild is needed when rendered content or site configuration changes.
- Use relative `.md` links inside the curriculum, numeric chapter prefixes,
  `title`/`description` frontmatter, and no `sidebar_label` on module indexes.
  Quote YAML values containing `: `. Put prose braces and JSX-looking text
  such as `<nil>` in code spans. Module status badges use `class`, as existing
  pages do. Broken links fail the site build.
- Verify the current OS, toolchain, C compiler, and Docker availability when a
  task depends on them. Windows paths and WSL caveats in older guides describe
  historical environments, not necessarily the current machine.

## Module review checklist

After drafting a module, review it and record findings in the session log:

- **Technical accuracy:** claim tags distinguish guarantees from implementation
  details; versions are named; primary sources support technical claims.
- **Difficulty and style:** assume the experienced learner's baseline; explain
  mechanisms, costs, failure modes and trade-offs without padding or repetition.
- **Prerequisites:** build on earlier modules without reteaching them. Add missing
  prerequisite edges to the dependency graph and the module's landing page.
  Avoid essential references to unwritten chapters.
- **Active work:** every chapter includes an experiment, exercise or predict-first
  prompt. Project pages answer the six template questions and define completion;
  checkpoints put attempts before collapsed, detailed solutions.
- **Recurring sections:** measurable “You should be able to” outcomes, design
  failure analysis, relevant interview perspectives, and typed further reading.
- **Evidence:** measurements name their machine and toolchain; arithmetic and
  assumptions are explicit; diagrams clarify the mechanism.
- **Navigation:** chapter order, module index, status badge and cross-references
  agree; the site builds without broken links or anchor warnings.
- **Trackers:** update status, knowledge-map structure, engineering checklist,
  and any changed roadmap outcomes or dependency edges. Do not mark learner
  mastery on their behalf or renumber modules without updating every reference.

## Leaving useful context

Update `authoring/STATUS.md` at session end with a short result, checks, unresolved
issues, and next work; do not advance the iteration for maintenance alone. After
module work, also update its index, knowledge-map concept lists, engineering
checklist, and any changed roadmap outcomes or dependency edges. Keep durable
navigation and pitfalls in `authoring/CONTEXT.md`; avoid duplicating the growing
session log or storing transient machine failures as project rules.

Follow the existing Git convention: commit completed logical units atomically
using `type(scope): summary`, the configured user identity, and no AI co-author
trailers. Preserve unrelated user changes. Never push unless asked. Keep private
notes, dependencies, build output, profiles, and binaries out of commits.
