package main

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"backend-mastery/labs/internal/pg"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// In the first part, giving out numbers is one step that nobody can disturb. This part looks for the
// SQL that keeps this promise, with a real PostgreSQL, writers, and two relays at the same time.

const schema = `
CREATE TABLE outbox (id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, n bigint, payload text);
CREATE INDEX ON outbox (id) WHERE n IS NULL;
CREATE TABLE relay (next bigint NOT NULL);
INSERT INTO relay VALUES (0);
CREATE TABLE history (id bigint, n bigint);
CREATE FUNCTION remember() RETURNS trigger LANGUAGE plpgsql AS
  $$ BEGIN INSERT INTO history VALUES (NEW.id, NEW.n); RETURN NEW; END $$;
CREATE TRIGGER remember AFTER UPDATE ON outbox FOR EACH ROW EXECUTE FUNCTION remember();`

const giveNumbers = `
WITH fresh AS (
  SELECT id, row_number() OVER (ORDER BY id) - 1 AS k
  FROM outbox WHERE n IS NULL ORDER BY id LIMIT 500
), taken AS (
  UPDATE relay SET next = next + (SELECT count(*) FROM fresh)
  RETURNING next - (SELECT count(*) FROM fresh) AS first
)
UPDATE outbox o SET n = taken.first + fresh.k
FROM fresh, taken WHERE o.id = fresh.id`

func numbers() {
	ctx := context.Background()
	server, err := pg.Start(ctx, true, pg.Fast...)
	if err != nil {
		log.Fatal(err)
	}
	defer server.Stop()
	fmt.Println("TWO RELAYS GIVE OUT NUMBERS, FOR 5 S                  rows  got a second number  numbers without a row")
	for _, lockFirst := range []bool{false, true} {
		db, err := pgxpool.New(ctx, server.URL("postgres"))
		must(err)
		_, err = db.Exec(ctx, "DROP TABLE IF EXISTS outbox, relay, history; DROP FUNCTION IF EXISTS remember")
		must(err)
		_, err = db.Exec(ctx, schema)
		must(err)
		end := time.Now().Add(5 * time.Second)
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				for time.Now().Before(end) {
					_, err := db.Exec(ctx, "INSERT INTO outbox (payload) VALUES ('an event')")
					must(err)
				}
			})
		}
		for range 2 {
			wg.Go(func() {
				for time.Now().Before(end.Add(200 * time.Millisecond)) {
					must(pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
						if lockFirst {
							if _, err := tx.Exec(ctx, "SELECT FROM relay FOR UPDATE"); err != nil {
								return err
							}
						}
						_, err := tx.Exec(ctx, giveNumbers)
						return err
					}))
				}
			})
		}
		wg.Wait()
		var rows, second, holes int
		must(db.QueryRow(ctx, `SELECT count(*), (SELECT count(*) FROM (SELECT id FROM history GROUP BY id HAVING count(*) > 1) x),
			(SELECT next FROM relay) - count(DISTINCT n) FROM outbox`).Scan(&rows, &second, &holes))
		name := "one statement that does everything"
		if lockFirst {
			name = "first SELECT … FOR UPDATE, then the same statement"
		}
		fmt.Printf("  %-50s %6d %20d %22d\n", name, rows, second, holes)
		db.Close()
	}
}

func must(err error) {
	if err != nil {
		log.Panic(err)
	}
}
