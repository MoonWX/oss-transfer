package jdnotify

import "github.com/MoonWX/oss-transfer/internal/objectevent"

// Decode validates the JD envelope after verification of its HTTP signature,
// or for a separately authenticated administrative import. Both the Master
// and an independent relay can parse events without loading the task store.
func Decode(body []byte) (string, []objectevent.Event, error) {
	return objectevent.DecodeJDCloud(body)
}
