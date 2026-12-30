package design

import (
	"reflect"
	"strings"
	"testing"
)

func page(body string) string {
	return "<!doctype html><html><head><style>.shared{}</style></head><body>" + body + "<script>shared()</script></body></html>"
}

const sample = `<header>Top</header>
<main data-screen="Find a hut" data-option="A: List first">list</main>
<main data-screen="Find a hut" data-option="B: Map first">map</main>
<main data-screen="Booked">done</main>`

func TestParse(t *testing.T) {
	t.Parallel()
	got, err := Parse(page(sample + `<div data-screen="予約">x</div><template><p data-screen="Ignored"></p></template>`))
	if err != nil {
		t.Fatal(err)
	}
	want := []Screen{
		{Key: "find-a-hut", Name: "Find a hut", Options: []Option{{"a", "A", "List first"}, {"b", "B", "Map first"}}},
		{Key: "booked", Name: "Booked"},
		{Key: "screen-3", Name: "予約"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}

	for body, problem := range map[string]string{
		`<p>none</p>`:                                                    "at least one",
		`<p data-screen=" "></p>`:                                        "must have a name",
		`<p data-option="A: x"></p>`:                                     "also has data-screen",
		strings.Repeat(`<p data-screen="Same"></p>`, 2):                  "more than once",
		`<p data-screen="S"></p><p data-screen="S" data-option="B"></p>`: "more than once",
		`<div data-screen="Outer"><p data-screen="Inner"></p></div>`:     "inside another",
		`<p data-screen="S" data-option="A: x"></p><p data-screen="S" data-option="A: y"></p>`: "two options",
		`<p data-screen="` + strings.Repeat("x", MaxNameRunes+1) + `"></p>`:                    "at most",
	} {
		if _, err := Parse(page(body)); err == nil || !strings.Contains(err.Error(), problem) {
			t.Errorf("%s: got %v, want %q", body, err, problem)
		}
	}
}

func TestDocument(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ screen, option, want string }{
		{"", "", "list"},
		{"find-a-hut", "b", "map"},
		{"find-a-hut", "z", "list"},
		{"booked", "b", "done"},
		{"renamed", "", "list"},
	} {
		got, err := Document(page(sample), tt.screen, tt.option)
		if err != nil {
			t.Fatal(err)
		}
		for _, text := range []string{"list", "map", "done"} {
			if strings.Contains(got, ">"+text+"<") != (text == tt.want) {
				t.Errorf("%s/%s: wrong screen for %q: %s", tt.screen, tt.option, text, got)
			}
		}
		for _, shared := range []string{".shared{}", "Top", "shared()"} {
			if !strings.Contains(got, shared) {
				t.Errorf("%s/%s: lost %q", tt.screen, tt.option, shared)
			}
		}
	}
}
