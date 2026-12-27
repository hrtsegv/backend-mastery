package main

import (
	"fmt"
	"math"
)

// home is a part of the world with its users: how many at the peak, and when that is (UTC).
type home struct {
	name    string
	peak    float64
	hour    float64
	nearest int // index of the region that takes over
}

var homes = []home{
	{"Europe", 40, 19, 1},
	{"US east", 30, 1, 2},
	{"US west", 15, 4, 1},
	{"Asia", 30, 13, 2},
}

// users is the load of a home at an hour: at night, a third of the peak is left.
func (h home) users(hour float64) float64 {
	return h.peak * (0.65 + 0.35*math.Cos(2*math.Pi*(hour-h.hour)/24))
}

// spread is the smallest number of servers with which any region of hs may fail, if its users can
// go to any other one. The rest must hold the highest sum, and every region its own users.
func spread(hs []home) (servers, highest float64) {
	peaks, largest := 0.0, 0.0
	for _, h := range hs {
		peaks, largest = peaks+h.peak, max(largest, h.peak)
	}
	for hour := 0.0; hour < 24; hour += 0.25 {
		sum := 0.0
		for _, h := range hs {
			sum += h.users(hour)
		}
		highest = max(highest, sum)
	}
	return max(peaks, highest+max(largest, highest/float64(len(hs)-1))), highest
}

func load() {
	_, highest := spread(homes)
	print := func(name string, servers float64) {
		fmt.Printf("%-66s %5.0f%%\n", name, 100*servers/highest)
	}
	fmt.Printf("Servers in all regions together. 100%% = enough for the busiest hour of the world\n\n")
	print("one region for everybody, no reserve", highest)
	print("two regions, each can hold everything", 2*highest)
	print("three regions, two of them can hold everything", 1.5*highest)
	fmt.Println()
	peaks := 0.0
	for _, h := range homes {
		peaks += h.peak
	}
	print("four regions near their users, no reserve", peaks)
	near := 0.0
	for r := range homes {
		most := 0.0
		for hour := 0.0; hour < 24; hour += 0.25 {
			own := homes[r].users(hour)
			most = max(most, own)
			for f, h := range homes {
				if f != r && h.nearest == r {
					most = max(most, own+h.users(hour))
				}
			}
		}
		near += most
	}
	print("... one may fail, its users go to the nearest region", near)
	any, _ := spread(homes)
	print("... one may fail, its users are spread over all the others", any)
	rest, _ := spread(homes[1:])
	print("... the same, but Europeans have to stay: two regions in Europe", 2*homes[0].peak+rest)
}
