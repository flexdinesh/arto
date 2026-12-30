package diagram_test

import (
	"errors"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/flexdinesh/arto/internal/diagram"
)

func TestRenderFlowchart(t *testing.T) {
	t.Parallel()
	extended(t)
	res, err := diagram.Render("flowchart LR\n  A[Agent] -->|create_post| M[MCP server]", diagram.Options{})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if res.Type != "flowchart" {
		t.Errorf("Type = %q, want flowchart", res.Type)
	}
	if !strings.HasPrefix(res.SVG, "<svg ") || !strings.HasSuffix(res.SVG, "</svg>") {
		t.Errorf("SVG is not one <svg> element: %.80q…", res.SVG)
	}
	for _, want := range []string{`class="ondine ondine-flowchart"`, ">Agent<", ">MCP server<", ">create_post<"} {
		if !strings.Contains(res.SVG, want) {
			t.Errorf("SVG missing %q", want)
		}
	}
	if res.Width <= 0 || res.Height <= 0 {
		t.Errorf("size = %vx%v, want positive", res.Width, res.Height)
	}
}

func TestRenderSequence(t *testing.T) {
	t.Parallel()
	extended(t)
	res, err := diagram.Render("sequenceDiagram\n  Browser->>Server: GET /\n  Server-->>Browser: 200", diagram.Options{})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if res.Type != "sequence" || !strings.Contains(res.SVG, "ondine-sequence") {
		t.Errorf("Type = %q, want a sequence SVG", res.Type)
	}
}

func TestRenderSyntaxError(t *testing.T) {
	t.Parallel()
	extended(t)
	_, err := diagram.Render("flowchart LR\n  A --> ", diagram.Options{})
	var re *diagram.RenderError
	if !errors.As(err, &re) {
		t.Fatalf("err = %v, want *RenderError", err)
	}
	if re.Code != "syntax" || re.Line != 3 || re.Message == "" {
		t.Errorf("RenderError = %+v, want a syntax error on line 3 with a message", re)
	}
	// The engine recovers: the next render works.
	if _, err := diagram.Render("flowchart LR\n  A --> B", diagram.Options{}); err != nil {
		t.Errorf("Render after error: %v", err)
	}
}

func TestRenderUnknownDiagram(t *testing.T) {
	t.Parallel()
	extended(t)
	_, err := diagram.Render("notADiagram\n  A --> B", diagram.Options{})
	var re *diagram.RenderError
	if !errors.As(err, &re) {
		t.Fatalf("err = %v, want *RenderError", err)
	}
}

func TestRenderOptions(t *testing.T) {
	t.Parallel()
	extended(t)
	src := "flowchart LR\n  A[Agent] --> B[Server]"
	plain, err := diagram.Render(src, diagram.Options{})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	small, err := diagram.Render(src, diagram.Options{IDPrefix: "d7", FontSize: 12})
	if err != nil {
		t.Fatalf("Render with options: %v", err)
	}
	if small.Width >= plain.Width {
		t.Errorf("width at 12px = %v, want less than at the default 16px (%v)", small.Width, plain.Width)
	}
}

func TestRenderDeterministic(t *testing.T) {
	t.Parallel()
	extended(t)
	// Gantt charts read the time; with no clock the output never changes.
	src := "gantt\n  dateFormat YYYY-MM-DD\n  section S\n  a :a1, 2024-01-01, 3d"
	first, err := diagram.Render(src, diagram.Options{})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	again, err := diagram.Render(src, diagram.Options{})
	if err != nil {
		t.Fatalf("Render again: %v", err)
	}
	if first.SVG != again.SVG {
		t.Error("gantt SVG differs between renders")
	}
}

func TestRenderConcurrent(t *testing.T) {
	t.Parallel()
	extended(t)
	var wg sync.WaitGroup
	// Two valid and two invalid renders exercise shared-engine concurrency
	// without starting sixteen WASM jobs outside go test's parallel limit.
	errs := make(chan error, 4)
	for i := range 4 {
		wg.Go(func() {
			src := "flowchart TD\n  A --> B"
			if i%2 == 1 {
				src = "flowchart TD\n  A -->"
			}
			_, err := diagram.Render(src, diagram.Options{})
			var re *diagram.RenderError
			if (i%2 == 0) != (err == nil) || (err != nil && !errors.As(err, &re)) {
				errs <- err
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("unexpected result: %v", err)
	}
}

// extended skips t unless ARTO_EXTENDED=1, as mise run check:extended sets:
// slow rendering checks stay out of required validation (ADR 0032).
func extended(t *testing.T) {
	t.Helper()
	if os.Getenv("ARTO_EXTENDED") != "1" {
		t.Skip("slow rendering check: runs in mise run check:extended (ARTO_EXTENDED=1)")
	}
}
