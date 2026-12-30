package ui

import (
	"encoding/json"
	"net/http"
	"sync/atomic"
)

// Count fixture traffic on the server so worker fetches and browser cache
// behavior cannot disappear from the browser's document resource timings.
type readerBrowserTraffic struct {
	requests atomic.Int64
	bytes    atomic.Int64
}

func (t *readerBrowserTraffic) measure(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t.requests.Add(1)
		next(readerBudgetResponse{w, &t.bytes}, r)
	}
}

type readerBudgetResponse struct {
	http.ResponseWriter
	bytes *atomic.Int64
}

func (w readerBudgetResponse) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	w.bytes.Add(int64(n))
	return n, err
}

func serveReaderBudget(mux *http.ServeMux, traffic map[string]*readerBrowserTraffic) {
	mux.HandleFunc("GET /reader-budget.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		http.ServeFile(w, r, "testdata/reader-budget.js")
	})
	mux.HandleFunc("GET /traffic", func(w http.ResponseWriter, _ *http.Request) {
		totals := make(map[string][2]int64, len(traffic))
		for name, t := range traffic {
			totals[name] = [2]int64{t.requests.Load(), t.bytes.Load()}
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(totals)
	})
}
