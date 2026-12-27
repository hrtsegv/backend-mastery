package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// One row for each night. A booking changes the rows of its nights in one transaction.
const schema = `
CREATE TABLE night (hotel int, kind text, day date, sold int NOT NULL DEFAULT 0, allowed int NOT NULL,
	PRIMARY KEY (hotel, kind, day));
INSERT INTO night SELECT h, 'double', date '2027-05-01' + d, 0, 200 FROM generate_series(1, 50) h, generate_series(0, 59) d;
CREATE TABLE booking (id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, hotel int, first date, nights int);`

const lockByDay = `SELECT FROM night WHERE hotel = 7 AND kind = 'double' AND day = ANY($1) ORDER BY day FOR UPDATE`

const sellAll = `UPDATE night SET sold = sold + 1
WHERE hotel = 7 AND kind = 'double' AND day = ANY($1) AND sold < allowed`

const sellOne = `UPDATE night SET sold = sold + 1
WHERE hotel = 7 AND kind = 'double' AND day = $1 AND sold < allowed`

var errFull = errors.New("full")

// nights lets 16 connections book the same hotel, 1,000 times each and for at most ten seconds.
func nights() {
	ctx := context.Background()
	out, err := exec.Command("docker", "run", "-d", "--rm", "-e", "POSTGRES_PASSWORD=lab", "postgres:18.7").Output()
	if err != nil {
		log.Fatal("docker run: ", err, " (-pg needs Docker)")
	}
	id := strings.TrimSpace(string(out))
	defer exec.Command("docker", "rm", "-f", "-v", id).Run()
	out, err = exec.Command("docker", "inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", id).Output()
	if err != nil {
		log.Print(err)
		return
	}
	address := "postgres://postgres:lab@" + strings.TrimSpace(string(out)) + "/postgres?sslmode=disable&pool_max_conns=16"
	db, err := pgxpool.New(ctx, address)
	if err != nil {
		log.Print(err)
		return
	}
	defer db.Close()
	for try := 0; db.Ping(ctx) != nil; try++ { // it's still starting
		if try == 100 {
			log.Print("PostgreSQL doesn't answer")
			return
		}
		time.Sleep(200 * time.Millisecond)
	}

	fmt.Println("16 connections book one to seven nights in the same hotel, 200 rooms per night. PostgreSQL 18.7.")
	fmt.Printf("%-44s %8s %8s %10s %10s %18s\n", "", "booked", "full", "deadlocks", "seconds", "most on one night")
	for _, way := range []string{"lock the nights by day, then one UPDATE", "one UPDATE for all nights", "an UPDATE for each night, by day",
		"an UPDATE for each night, as they come"} {
		if _, err := db.Exec(ctx, "DROP TABLE IF EXISTS night, booking;"+schema); err != nil {
			log.Print(err)
			return
		}
		var booked, full, dead atomic.Int64
		var wg sync.WaitGroup
		begin := time.Now()
		for w := range 16 {
			wg.Go(func() {
				r := rand.New(rand.NewPCG(19, uint64(w)))
				for i := 0; i < 1000 && time.Since(begin) < 10*time.Second; i++ {
					days := stay(r)
					var pg *pgconn.PgError
					switch err := book(ctx, db, way, days); {
					case err == nil:
						booked.Add(1)
					case errors.Is(err, errFull):
						full.Add(1)
					case errors.As(err, &pg) && pg.Code == "40P01":
						dead.Add(1)
					default:
						log.Print(err)
						return
					}
				}
			})
		}
		wg.Wait()
		seconds := time.Since(begin).Seconds()
		var most int
		if err := db.QueryRow(ctx, "SELECT max(sold) FROM night").Scan(&most); err != nil {
			log.Print(err)
			return
		}
		fmt.Printf("%-44s %8s %8s %10d %10.1f %18d\n", way, group(int(booked.Load())), group(int(full.Load())), dead.Load(), seconds, most)
	}
}

// stay returns the nights of a booking. Half of the callers send them in the wrong order.
func stay(r *rand.Rand) (days []time.Time) {
	first := time.Date(2027, 5, 1+r.IntN(20), 0, 0, 0, 0, time.UTC)
	for i := range 1 + r.IntN(7) {
		days = append(days, first.AddDate(0, 0, i))
	}
	if r.IntN(2) == 0 {
		slices.Reverse(days)
	}
	return days
}

func book(ctx context.Context, db *pgxpool.Pool, way string, days []time.Time) error {
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		changed := int64(0)
		switch way {
		case "lock the nights by day, then one UPDATE":
			if _, err := tx.Exec(ctx, lockByDay, days); err != nil {
				return err
			}
			fallthrough
		case "one UPDATE for all nights":
			t, err := tx.Exec(ctx, sellAll, days)
			if err != nil {
				return err
			}
			changed = t.RowsAffected()
		default:
			if way == "an UPDATE for each night, by day" {
				slices.SortFunc(days, time.Time.Compare)
			}
			for _, d := range days {
				t, err := tx.Exec(ctx, sellOne, d)
				if err != nil {
					return err
				}
				changed += t.RowsAffected()
			}
		}
		if changed != int64(len(days)) {
			return errFull // rolls everything back
		}
		_, err := tx.Exec(ctx, "INSERT INTO booking (hotel, first, nights) VALUES (7, $1, $2)", slices.MinFunc(days, time.Time.Compare), len(days))
		return err
	})
}
