package greatings

import "github.com/romshark/toki"

func Casual(r toki.Reader, name toki.String) string {
	// Informal greeting shown to returning users on the home page.
	return r.String("Hey {name}, what's up?", name)
}

func Formal(r toki.Reader, name toki.String) string {
	// Polite greeting used on official pages and in formal correspondence.
	return r.String("Good day, {name}. Welcome.", name)
}

func Farewell(r toki.Reader, name toki.String) string {
	// Friendly goodbye shown when the user logs out or leaves a session.
	return r.String("See you later, {name}!", name)
}
