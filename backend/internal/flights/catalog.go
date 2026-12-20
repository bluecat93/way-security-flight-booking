// Package flights is the fixed flight catalog: which flights exist and what
// their seat layout looks like. It never changes while the app runs.
//
// Seat *status* (free / held / booked) is NOT stored here. That lives in each
// flight's FlightWorkflow in Temporal, because it changes all the time and
// must be safe when two users click the same seat at once.
package flights

import (
	_ "embed" // needed for the //go:embed line below
	"encoding/json"
	"fmt"
	"strconv"

	"flightbooking/internal/shared"
)

// go:embed copies flights.json into the compiled program at build time, so
// the binary does not need the file next to it when it runs.
//
//go:embed flights.json
var flightsJSON []byte

// catalog is parsed once, when the package is first loaded.
var catalog = mustLoad(flightsJSON)

// All returns every flight in the catalog, in file order.
// It returns a copy, so callers can't accidentally modify the catalog.
func All() []shared.Flight {
	out := make([]shared.Flight, len(catalog))
	copy(out, catalog)
	return out
}

// Get returns the flight with the given ID, and false if there is none.
func Get(id string) (shared.Flight, bool) {
	for _, f := range catalog {
		if f.ID == id {
			return f, true
		}
	}
	return shared.Flight{}, false
}

// SeatIDs lists every seat on the flight in display order:
// "1A", "1B", ... "1F", "2A", ... "10F".
func SeatIDs(f shared.Flight) []string {
	ids := make([]string, 0, f.Rows*len(f.SeatLetters))
	for row := 1; row <= f.Rows; row++ {
		for _, letter := range f.SeatLetters {
			ids = append(ids, SeatID(row, letter))
		}
	}
	return ids
}

// SeatID builds a seat ID from a row number and a letter, e.g. (3, "C") → "3C".
func SeatID(row int, letter string) string {
	return strconv.Itoa(row) + letter
}

// ParseSeatID splits a seat ID into row and letter and checks that the seat
// exists on this flight. "3C" → (3, "C", true); "0A", "11A", "3Z", "C3" → false.
func ParseSeatID(f shared.Flight, id string) (row int, letter string, ok bool) {
	for _, l := range f.SeatLetters {
		if len(id) <= len(l) || id[len(id)-len(l):] != l {
			continue
		}
		numPart := id[:len(id)-len(l)]
		// Reject things like "03A" or "+3A": the row must be written plainly.
		n, err := strconv.Atoi(numPart)
		if err != nil || strconv.Itoa(n) != numPart {
			return 0, "", false
		}
		if n < 1 || n > f.Rows {
			return 0, "", false
		}
		return n, l, true
	}
	return 0, "", false
}

// IsValidSeat reports whether the seat ID exists on this flight.
func IsValidSeat(f shared.Flight, id string) bool {
	_, _, ok := ParseSeatID(f, id)
	return ok
}

// mustLoad parses and sanity-checks the catalog. A broken flights.json is a
// programming mistake, so we stop the program immediately (panic) instead of
// running with bad data.
func mustLoad(data []byte) []shared.Flight {
	flights, err := parse(data)
	if err != nil {
		panic("flights.json: " + err.Error())
	}
	return flights
}

// parse decodes and validates catalog JSON. Separate from mustLoad so tests
// can check that bad input is rejected.
func parse(data []byte) ([]shared.Flight, error) {
	var flights []shared.Flight
	if err := json.Unmarshal(data, &flights); err != nil {
		return nil, err
	}
	if len(flights) == 0 {
		return nil, fmt.Errorf("no flights defined")
	}
	seen := map[string]bool{}
	for _, f := range flights {
		switch {
		case f.ID == "":
			return nil, fmt.Errorf("a flight has no id")
		case seen[f.ID]:
			return nil, fmt.Errorf("duplicate flight id %q", f.ID)
		case f.Rows < 1:
			return nil, fmt.Errorf("flight %s: rows must be at least 1", f.ID)
		case len(f.SeatLetters) == 0:
			return nil, fmt.Errorf("flight %s: no seat letters", f.ID)
		}
		seen[f.ID] = true
	}
	return flights, nil
}
