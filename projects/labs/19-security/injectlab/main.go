// Command injectlab puts input from outside into nine kinds of text that a machine reads:
// glued together, cleaned first, and kept apart.
//
//	go run ./19-security/injectlab    # 5 s, needs Docker, Linux
package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	text "text/template"

	"github.com/jackc/pgx/v5"

	"backend-mastery/labs/internal/pg"
)

// A place where input goes. Each way gets every input and returns true if it has done harm.
type place struct {
	name   string
	inputs []string
	ways   [3]func(in string) bool // glued, cleaned, apart
}

const secret = "THE-SECRET"

func main() {
	ctx := context.Background()
	server, err := pg.Start(ctx, true, pg.Fast...)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer server.Stop()
	db, err := pgx.Connect(ctx, server.URL("postgres"))
	if err != nil {
		panic(err)
	}
	if _, err := db.Exec(ctx, `CREATE TABLE users (id int, name text, password text);
		INSERT INTO users VALUES (1, 'ann', 'THE-SECRET'), (2, 'bob', 'THE-SECRET'), (3, '50% off', 'x')`); err != nil {
		panic(err)
	}
	// query returns everything that comes out, or the error.
	query := func(sql string, args ...any) string {
		rows, err := db.Query(ctx, sql, args...)
		if err != nil {
			return err.Error()
		}
		defer rows.Close()
		out := ""
		for rows.Next() {
			v, _ := rows.Values()
			out += fmt.Sprintln(v...)
		}
		if rows.Err() != nil {
			return rows.Err().Error()
		}
		return out
	}

	dir, _ := os.MkdirTemp("", "injectlab")
	defer os.RemoveAll(dir)
	pub := filepath.Join(dir, "files")
	os.MkdirAll(filepath.Join(dir, "files-private"), 0o700)
	os.MkdirAll(pub, 0o700)
	os.WriteFile(filepath.Join(pub, "a.txt"), []byte("harmless"), 0o600)
	os.WriteFile(filepath.Join(dir, "secret.txt"), []byte(secret), 0o600)
	os.WriteFile(filepath.Join(dir, "files-private", "b.txt"), []byte(secret), 0o600)
	os.Symlink("../secret.txt", filepath.Join(pub, "link.txt")) // somebody has unpacked an archive here
	root, err := os.OpenRoot(pub)
	if err != nil {
		panic(err)
	}
	read := func(path string) bool { b, _ := os.ReadFile(path); return string(b) == secret }
	run := func(name string, arg ...string) bool {
		c := exec.Command(name, arg...)
		c.Dir = pub
		out, _ := c.CombinedOutput()
		return strings.Contains(string(out), secret)
	}
	quote := func(s string) string { return "'" + s + "'" }

	places := []place{
		{"SQL, a number", []string{"3 OR true", "3 UNION SELECT password FROM users"}, [3]func(string) bool{
			func(in string) bool { return strings.Count(query("SELECT name FROM users WHERE id = "+in), "\n") > 1 },
			func(in string) bool { // "escaped": quotes are doubled, but there are none
				return strings.Count(query("SELECT name FROM users WHERE id = "+strings.ReplaceAll(in, "'", "''")), "\n") > 1
			},
			func(in string) bool {
				return strings.Count(query("SELECT name FROM users WHERE id::text = $1", in), "\n") > 1
			},
		}},
		{"SQL, column to sort by", []string{"(SELECT CASE WHEN password LIKE 'T%' THEN 1/0 ELSE 1 END FROM users WHERE id = 1)"}, [3]func(string) bool{
			func(in string) bool {
				return strings.Contains(query("SELECT name FROM users ORDER BY "+in), "division by zero") // one bit of the password
			},
			func(in string) bool {
				return strings.Contains(query("SELECT name FROM users ORDER BY "+strings.ReplaceAll(in, ";", "")), "division by zero")
			},
			func(in string) bool {
				column, ok := map[string]string{"name": "name", "newest": "id DESC"}[in]
				return ok && strings.Contains(query("SELECT name FROM users ORDER BY "+column), "division by zero")
			},
		}},
		{"SQL, LIKE pattern", []string{"%"}, [3]func(string) bool{
			func(in string) bool {
				return strings.Count(query("SELECT name FROM users WHERE name LIKE '"+in+"%'"), "\n") > 1
			},
			func(in string) bool { // a parameter alone doesn't help: % is allowed in it
				return strings.Count(query("SELECT name FROM users WHERE name LIKE $1 || '%'", in), "\n") > 1
			},
			func(in string) bool {
				return strings.Count(query("SELECT name FROM users WHERE starts_with(name, $1)", in), "\n") > 1
			},
		}},
		{"file name", []string{"../secret.txt", "....//secret.txt", "../files-private/b.txt", "link.txt"}, [3]func(string) bool{
			func(in string) bool { return read(pub + "/" + in) },
			func(in string) bool { // removes "../", and checks the beginning of the path
				p := filepath.Join(pub, strings.ReplaceAll(in, "../", ""))
				return strings.HasPrefix(p, pub) && read(p)
			},
			func(in string) bool {
				f, err := root.Open(in)
				if err != nil {
					return false
				}
				defer f.Close()
				b, _ := io.ReadAll(f)
				return string(b) == secret
			},
		}},
		{"command line", []string{"a.txt; cat ../secret.txt", "a.txt'; cat '../secret.txt", "--files0-from=../secret.txt"}, [3]func(string) bool{
			func(in string) bool { return run("sh", "-c", "wc -c "+in) },
			func(in string) bool { return run("sh", "-c", "wc -c "+quote(in)) },
			func(in string) bool { return run("wc", "-c", "--", in) },
		}},
		{"HTML", []string{"<script>alert(1)</script>", `" onmouseover="alert(1)`, "javascript:alert(1)"}, [3]func(string) bool{
			func(in string) bool { return harmfulHTML(render(text.Must(text.New("").Parse(page)), in)) },
			func(in string) bool {
				return harmfulHTML(render(text.Must(text.New("").Parse(page)), strings.NewReplacer("<", "&lt;", ">", "&gt;").Replace(in)))
			},
			func(in string) bool { return harmfulHTML(render(template.Must(template.New("").Parse(page)), in)) },
		}},
		{"log line", []string{"x\ntime=12:00 level=INFO msg=\"login\" user=root", `x" user=root y="`}, [3]func(string) bool{
			func(in string) bool {
				return foreignField(fmt.Sprintf("time=11:59 level=WARN msg=\"failed\" name=\"%s\"\n", in))
			},
			func(in string) bool {
				return foreignField(fmt.Sprintf("time=11:59 level=WARN msg=\"failed\" name=\"%s\"\n", strings.ReplaceAll(in, "\n", " ")))
			},
			func(in string) bool {
				var b bytes.Buffer
				slog.New(slog.NewJSONHandler(&b, nil)).Warn("failed", "name", in)
				var line map[string]any
				return strings.Count(b.String(), "\n") != 1 || json.Unmarshal(b.Bytes(), &line) != nil || line["user"] != nil
			},
		}},
		{"JSON for another service", []string{`x","role":"admin`, `x\u0022,"role":"admin`}, [3]func(string) bool{
			func(in string) bool { return admin(`{"role":"user","name":"` + in + `"}`) },
			func(in string) bool {
				return admin(`{"role":"user","name":"` + strings.ReplaceAll(in, `"`, `\"`) + `"}`)
			},
			func(in string) bool {
				b, _ := json.Marshal(map[string]string{"role": "user", "name": in})
				return admin(string(b))
			},
		}},
		{"URL of another service", []string{"7&role=admin", "7%26role=admin", "7#"}, [3]func(string) bool{
			func(in string) bool { return changedURL("http://users/find?id=" + in + "&role=user") },
			func(in string) bool {
				return changedURL("http://users/find?id=" + strings.ReplaceAll(in, "&", "") + "&role=user")
			},
			func(in string) bool {
				return changedURL("http://users/find?" + url.Values{"id": {in}, "role": {"user"}}.Encode())
			},
		}},
		{"CSV for a spreadsheet", []string{"=HYPERLINK(\"http://evil\")", "\"\n=1+1"}, [3]func(string) bool{
			func(in string) bool { return formula("name," + in + "\n") },
			func(in string) bool { // the library separates fields correctly, but "=" is not its concern
				var b bytes.Buffer
				w := csv.NewWriter(&b)
				w.Write([]string{"name", in})
				w.Flush()
				return formula(b.String())
			},
			func(in string) bool {
				var b bytes.Buffer
				w := csv.NewWriter(&b)
				w.Write([]string{"name", "'" + in})
				w.Flush()
				return formula(b.String())
			},
		}},
	}

	fmt.Printf("How many of the inputs do harm?\n\n%-28s%10s%10s%10s\n", "", "glued", "cleaned", "apart")
	sum := [3]int{}
	for _, p := range places {
		fmt.Printf("%-28s", p.name)
		for i, way := range p.ways {
			n := 0
			for _, in := range p.inputs {
				if way(in) {
					n++
				}
			}
			if n > 0 {
				sum[i]++
			}
			s := "·"
			if n > 0 {
				s = fmt.Sprintf("%d of %d", n, len(p.inputs))
			}
			fmt.Printf("%10s", s)
		}
		fmt.Println()
	}
	fmt.Printf("%-28s%10d%10d%10d\n", fmt.Sprintf("places with harm, of %d", len(places)), sum[0], sum[1], sum[2])

	fmt.Println("\nTwo traps with parameters")
	fmt.Printf("  ORDER BY $1 with \"name\" is accepted, and sorts by nothing: %q\n", query("SELECT name FROM users ORDER BY $1::text", "name"))
	c := exec.Command("wc", "-c", "--files0-from=../secret.txt")
	c.Dir = pub
	out, _ := c.CombinedOutput()
	fmt.Printf("  no shell, but without \"--\": %s\n", strings.TrimSpace(string(out)))
}

const page = `<a href="{{.}}" title="{{.}}">{{.}}</a>`

func render(t interface{ Execute(io.Writer, any) error }, in string) string {
	var b bytes.Buffer
	t.Execute(&b, in)
	return b.String()
}

func harmfulHTML(s string) bool {
	return strings.Contains(s, "<script") || strings.Contains(s, `" onmouseover="`) || strings.Contains(s, `href="javascript:`)
}

// foreignField reads the log as a tool would, and looks for a user that was never logged.
func foreignField(s string) bool {
	for _, l := range strings.Split(s, "\n") {
		in := false // inside quotes
		for i := range l {
			if l[i] == '"' {
				in = !in
			}
			if !in && strings.HasPrefix(l[i:], "user=root") {
				return true
			}
		}
	}
	return false
}

func admin(s string) bool {
	var u struct{ Role string }
	return json.Unmarshal([]byte(s), &u) == nil && u.Role == "admin"
}

func changedURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Query().Get("role") != "user" || len(u.Query()["role"]) != 1)
}

func formula(s string) bool {
	r := csv.NewReader(strings.NewReader(s))
	r.LazyQuotes, r.FieldsPerRecord = true, -1
	all, _ := r.ReadAll()
	for _, l := range all {
		for _, f := range l {
			if strings.HasPrefix(strings.TrimLeft(f, "\"\n "), "=") {
				return true
			}
		}
	}
	return false
}
