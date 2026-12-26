---
title: "We escaped every quote, and there were no quotes"
sidebar_label: Data that becomes code
description: "Ten places where input is put into a text that a machine reads: SQL, file names, command lines, HTML, logs, JSON, URLs, spreadsheets. Glued together, all ten can be attacked. Cleaned first, nine. Kept apart, none. And why a parameter alone isn't always enough."
---

# We escaped every quote, and there were no quotes

*This story is constructed. The attacks are carried out below.*

After an SQL injection, a team introduces a function `clean`. It doubles all quotes. It's called everywhere, a linter makes sure of it, and the injection from back then doesn't work any more.

A year later, somebody opens `/users?id=3 OR true` and gets the whole table. The query is `… WHERE id = ` plus the cleaned input. `clean` has done its work: there wasn't a single quote in it.

:::tip[Predict first]
`injectlab` puts input into ten places: a number in SQL, a column to sort by, a `LIKE` pattern, a file name, a command line, HTML, a log line, JSON, a URL, a CSV file for a spreadsheet. In how many of the ten does harm occur if the text is (a) glued together, (b) cleaned first, in the usual way, (c) passed separately from the code?
:::

## One mistake with ten names

SQL injection, command injection, XSS, path traversal, log forging, header injection. The books have a chapter for each. It's always the same mistake: **a program writes a text for a machine, and puts foreign characters in the middle of it. The machine reads everything as one text.** It can't know which characters come from you.

There are three ways to deal with it:

1. **Gluing.** `"… WHERE id = " + input`
2. **Cleaning.** Remove or escape everything that's dangerous, then glue.
3. **Keeping apart.** Hand over the fixed part and the foreign part separately, or let a library write the text that knows the grammar.

| Place | Glued | Cleaned | Apart |
|---|:-:|:-:|:-:|
| SQL, a number | 2 of 2 | 2 of 2 | · |
| SQL, column to sort by | 1 of 1 | 1 of 1 | · |
| SQL, `LIKE` pattern | 1 of 1 | 1 of 1 | · |
| File name | 3 of 4 | 1 of 4 | · |
| Command line | 2 of 3 | 2 of 3 | · |
| HTML | 3 of 3 | 2 of 3 | · |
| Log line | 2 of 2 | 1 of 2 | · |
| JSON for another service | 1 of 2 | · | · |
| URL of another service | 2 of 3 | 1 of 3 | · |
| CSV for a spreadsheet | 2 of 2 | 2 of 2 | · |
| **Places with harm** | **10** | **9** | **0** |

**Cleaning closed one of ten places.** It isn't that the filters were especially bad. They're the ones that you find in real code: doubling quotes, removing `../`, replacing `<` and `>`, removing line breaks. The problem is the direction. A filter lists what's dangerous, and it has to know *all* of it, for exactly this place. Whoever attacks needs one gap.

## Place by place

### SQL

Values go into parameters. That's known, and it works:

```go
rows, err := db.Query(ctx, `SELECT name FROM users WHERE id = $1`, id)
```

The server gets the text and the value separately, and has already understood the text when it looks at the value. But a parameter stands for a **value**, not for a piece of SQL. That's where the other two rows come from.

**The column to sort by** can't be a parameter. `ORDER BY $1` with the value `"name"` isn't an error. It sorts by the constant text "name", that is, not at all. So somebody glues it in after all, and then an attacker can ask a yes-or-no question about the password with each request: `(SELECT CASE WHEN password LIKE 'T%' THEN 1/0 ELSE 1 END …)`. If an error comes back, the first letter was right. The answer is a list of your own:

```go
var sortBy = map[string]string{"name": "name", "newest": "id DESC"}

column, ok := sortBy[r.FormValue("sort")]
if !ok {
	column = "id"
}
```

The input *chooses* from your texts. It never becomes one.

**In a `LIKE` pattern**, `%` and `_` have a meaning, also inside a parameter. A search for `%` returns everybody. That isn't an SQL injection, but it's the same mistake one level deeper: the pattern is a small language of its own. `starts_with(name, $1)` has none.

### File names

`filepath.Join(dir, input)` cleans up the path and then happily leaves the directory. The filter that removes `../` turns `....//` into `../`, which `Join` in turn resolves. And there's the check for the beginning of the path: `/data/files-private/b.txt` does begin with `/data/files`.

Since Go 1.24, there's a tool that doesn't look at the text, but walks along the path and stops at the border:

```go
root, err := os.OpenRoot("/data/files") // once, at the start
// …
f, err := root.Open(name) // "../", absolute paths and
                          // symlinks that lead outside: an error
```

It also stops symbolic links that point to the outside, which no check of the text can do. If somebody can write files into your directory (for example, by unpacking an archive), then that's the attack that counts. `filepath.IsLocal` only checks the text. It's right for names within a ZIP file, before you've written anything.

### Command lines

Every shell is a programming language. In the lab, quotes around the input don't help, because the input contains quotes. **Don't start a shell.** `exec.Command` takes the arguments as a list:

```go
cmd := exec.CommandContext(ctx, "wc", "-c", "--", name)
```

The `"--"` is the second half. Without it, a file name that begins with a dash is an *option*. The lab gives `wc` the name `--files0-from=../secret.txt`, and `wc` prints the secret in its error message. Many programs have options that write files or start other programs. `git`, `tar`, `curl` and `ssh` are known for it.

### HTML

`html/template` knows where it is. In the same template, the same input is treated differently in an attribute, in the text, in an address and in a script. `text/template` looks exactly the same and does nothing.

```go
import "html/template" // not text/template
```

Two holes remain: `template.HTML(input)` says "trust me", and data that a *script* later puts into the page with `innerHTML`. In addition, a `Content-Security-Policy` that only allows scripts from your own server makes many of the remaining mistakes harmless.

### Logs, headers, JSON, URLs

- **Logs.** A name with a line break makes a second log line: `time=12:00 msg="login" user=root`. Whoever investigates later believes it. `slog` with the JSON handler escapes it. If you print to a terminal, control characters are also input.
- **HTTP headers** have line breaks as separators. Go's `net/http` replaces them by spaces when it writes a response **[Implementation detail: Go 1.26]**, and other languages and older proxies don't.
- **JSON** with `fmt.Sprintf`: `x","role":"admin` as a name, and there's a second field. `json.Marshal` always.
- **URLs.** `"…?id=" + input + "&role=user"` with the input `7&role=admin`, or `7#`, which cuts off the rest. `url.Values{}.Encode()` for the query, `url.PathEscape` for a part of the path.

### Spreadsheets, where the library is right and it still goes wrong

`encoding/csv` writes everything correctly. Then a person opens the file in a spreadsheet, and a cell that begins with `=` is a *formula*. It can load addresses from the internet, with data from other cells in them. The machine that reads your text isn't always the one you're thinking of.

An apostrophe in front helps, and changes the data. **[Common practice]** For people: write real `.xlsx` files with typed cells. For machines: leave the CSV as it is.

## Reading is an attack surface, too

The other direction is input that your *own* program understands. `json.Unmarshal` into a struct creates numbers, texts and lists, nothing else. That's harmless, apart from the size ([Chapter 11](./11-replay-and-abuse.md#small-requests-big-work)).

There are formats that can do more. Python's `pickle`, Java's serialization and YAML with types can create *any object*, and so run code. There, reading foreign data means running foreign programs. In Go, this doesn't exist in this form, but there are smaller relatives: `encoding/gob` isn't made for hostile input, and says so in its documentation; an XML document may point to other files; an archive contains file names (see above).

**Parse, don't check.** Turn the input into a type of its own at the border, and only work with this type inside:

```go
type CustomerID int64 // can't contain "3 OR true"

func ParseCustomerID(s string) (CustomerID, error) { /* … */ }
```

Then the question of whether a value has been checked is answered by the compiler.

## A second line

Every wall has a hole one day. What does an attack bring if one of the ten places was forgotten after all?

- The service's database role may neither create tables nor read those of others ([Chapter 5](./05-authorization.md)).
- The process runs without a shell in the image, as a user without rights, with a read-only file system.
- Outgoing connections only go to known destinations ([Chapter 9](./09-ssrf.md)).

A web application firewall belongs into this row, not into the first one. It's a filter, with the weakness of all filters, and it knows your program even less than you do. It's good for one thing: buying a day until the repair is out.

## What breaks this design?

- **The second time.** The name was stored with a parameter, correctly. Next week, a report reads it from the database and glues it into a query, because "it comes from our own database". Foreign is where it was typed in, not where it's stored now.
- **The library with a back door.** Every query builder has a function for "raw SQL", and somebody uses it. Look for `Raw(`, `template.HTML(`, `"sh", "-c"` in the review. A linter can do that.
- **Escaped twice.** `&amp;amp;` on the page. Whoever escapes when *storing* has to know for which place. Escape when writing out, at the last moment.
- **AI in the middle.** A language model reads instructions and data as one text, and there's no way to keep them apart. Treat its output like input from a stranger, and give it only the rights of the person who's asking.

## Experiment

```bash
cd projects/labs
go run ./19-security/injectlab     # about 3 seconds, needs Docker
```

1. Improve the filter for the file name until none of the four inputs gets through. Then invent a fifth. How many rounds do you manage before you prefer `os.Root`?
2. Add an 11th place: a mail with a `Subject` from the input. Which characters are dangerous? What does `net/mail` or `mime.QEncoding` do?
3. Replace `ORDER BY` + column with `pgx.Identifier{column}.Sanitize()`. Does it stop the attack? What does somebody still get by sorting by `password`?

## Exercises

1. **Review.** `exec.Command("convert", in, "-resize", size, out)`, where `size` comes from the URL. There's no shell. Find an attack, and the smallest repair.
2. **Search.** Look through a project of yours for `Sprintf` whose result goes to a database, a shell, a URL or a log. How many are there? Which one would you repair first, and why?
3. **Design.** Customers may write their own mail templates, with the names of variables. Which template language do you give them? Name three things it must not be able to do.
4. **Explain it.** Why is a prepared statement safe even if the input contains quotes? Answer without the word "escape".

## Common misconceptions

- **"We validate all input."** Good, for other reasons. `O'Brien` is a valid name, and `=1+1` a valid comment.
- **"The ORM protects us."** As long as nobody uses `Raw`, and nobody sorts by a parameter.
- **"It's an internal tool."** The data in it comes from outside.
- **"We have no HTML, only an API."** Somebody displays what your API returns.

## Interview perspective

"How do you prevent SQL injection?" has a one-word answer, and every candidate knows it. What's remembered is the sentence after it: parameters stand for values only, so for column names there's a list, and `LIKE` has its own special characters. And if you can name the common principle (*don't glue data into a text that a machine reads*), you've answered the next four questions as well.

## Solution to the prediction

(a) In all **10**, (b) in **9**, (c) in **none**.

## Summary

Ten kinds of injection are one mistake: foreign characters in a text that a machine reads. Filters have to know everything that's dangerous, and they failed in nine of ten places. Keep code and data apart: parameters, a list of arguments, `os.Root`, templates that know their place, encoders that know the grammar. Where the foreign part has to become code (a column, a direction), let it choose from your own list. And limit what the process may do, for the place you've forgotten.

## Further reading

- [Traversal-resistant file APIs](https://go.dev/blog/osroot) — The Go Blog (type: article). `os.Root`, and why checking the text isn't enough.
- [OWASP Injection Prevention Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Injection_Prevention_Cheat_Sheet.html) (type: guide).
- [Parse, don't validate](https://lexi-lambda.github.io/blog/2019/11/05/parse-don-t-validate/) — Alexis King (type: article). The idea with the types, in Haskell, but readable for everybody.
