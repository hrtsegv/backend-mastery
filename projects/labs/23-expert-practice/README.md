# Labs for Module 23: Expert Practice

Run everything from `projects/labs`.

| Command | Chapter | Time |
|---|---|---|
| `go run ./23-expert-practice/togetherlab -repo <a git repository>` | 1 | 1 s, needs `git` and a clone |
| `go test -v ./23-expert-practice/reviewlab/...` | 2 | 1 s |
| `go run ./23-expert-practice/cardlab` | 3 | 1 s |

Notes:

- `togetherlab` only reads the history. `git clone --bare --filter=blob:none <url>` is enough, and
  small. With a fixed `-until` and the same branch, it prints the same again.
- **`reviewlab` is flawed on purpose.** It contains three pull requests with ten planted bugs, and
  the tests called `TestProof…` pass *because* the code is wrong. Review the code before you read
  them. `RACE=1 go test -race -run Counter ./23-expert-practice/reviewlab/prices` has to fail.
- `cardlab` tries all orders of a small world. The first rules in it are wrong on purpose, and it
  contains the solution to the design in Chapter 3.
