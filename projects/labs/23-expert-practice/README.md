# Labs for Module 23: Expert Practice

Run everything from `projects/labs`.

| Command | Chapter | Time |
|---|---|---|
| `go run ./23-expert-practice/togetherlab -repo <a git repository>` | 1 | 1 s, needs `git` and a clone |
| `go test -v ./23-expert-practice/reviewlab/...` | 2 | 1 s |
| `go run ./23-expert-practice/cardlab` | 3 | 1 s |
| `go run ./23-expert-practice/rescuelab` | 5 | 40 s, needs PostgreSQL |
| `go run ./23-expert-practice/chainlab` | 6 | 12 s |
| `go run ./23-expert-practice/asklab -n 5 -seed 1` | 7 | 1 s |
| `go run ./23-expert-practice/answerlab` | 8 | 1 s |
| `go test -race ./23-expert-practice/gradlab/...` | 8 | 1 s |

Notes:

- `togetherlab` only reads the history. `git clone --bare --filter=blob:none <url>` is enough, and
  small. With a fixed `-until` and the same branch, it prints the same again.
- **`reviewlab` is flawed on purpose.** It contains three pull requests with ten planted bugs, and
  the tests called `TestProof…` pass *because* the code is wrong. Review the code before you read
  them. `RACE=1 go test -race -run Counter ./23-expert-practice/reviewlab/prices` has to fail.
- `cardlab` tries all orders of a small world. The first rules in it are wrong on purpose, and it
  contains the solution to the design in Chapter 3.
- **`gradlab` is the seventh graduation assessment, and it's flawed on purpose.** Review
  `gradlab/webhook/webhook.go` before you open `proof_test.go` or anything in `gradlab/closing`.
  The proofs only run with a build tag, and they pass *because* the code is wrong:
  `go test -tags solution -v ./23-expert-practice/gradlab/...`
- `rescuelab` uses the real job queue River, v0.51.3, and kills a process of its own with SIGKILL.
  `DATABASE_URL` names the database. **It deletes and recreates the schemas `rescuelab_*` there**, so
  use a throwaway one:

  ```bash
  docker run -d --rm --name rescuelab-pg -e POSTGRES_PASSWORD=lab \
    -p 127.0.0.1:55439:5432 postgres:18
  export DATABASE_URL=postgres://postgres:lab@127.0.0.1:55439/postgres
  ```
