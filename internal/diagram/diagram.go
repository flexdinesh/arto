// Package diagram compiles Mermaid source to SVG with Ondine, a Rust diagram
// compiler vendored as WebAssembly (see ondine/VERSION.txt) and run by wazero.
//
// The module compiles once, on the first Render, and one instance serves
// every call in turn. Output depends only on the source and options: the
// compiler gets no clock, so gantt charts draw no "today" marker.
package diagram

import (
	"context"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sync"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

//go:embed ondine/all.wasm
var wasm []byte

// Options tune one render. Zero values take Ondine's defaults.
type Options struct {
	IDPrefix string  // prefix for element IDs, to keep several diagrams on one page apart
	FontSize float64 // label size in pixels; Ondine defaults to 16
}

// Result is a rendered diagram.
type Result struct {
	SVG    string // a complete <svg> element, themed by --ondine-* CSS custom properties
	Type   string // detected diagram type, e.g. "flowchart"
	Width  float64
	Height float64
}

// RenderError reports source Ondine cannot render. Messages match Mermaid's
// diagnostics.
type RenderError struct {
	Code    string // kind of failure, e.g. "syntax" or "unsupported-diagram"
	Type    string // detected diagram type, when known
	Line    int    // one-based, or 0 without a position
	Column  int    // one-based, or 0 without a position
	Snippet string // the offending line with a caret under the column, or empty
	Message string
}

func (e *RenderError) Error() string {
	if e.Line == 0 {
		return fmt.Sprintf("diagram: %s: %s", e.Code, e.Message)
	}
	return fmt.Sprintf("diagram: %s at %d:%d: %s", e.Code, e.Line, e.Column, e.Message)
}

// Render compiles Mermaid source to SVG. Source Ondine rejects returns a
// *RenderError; any other error is an engine failure.
func Render(src string, opts Options) (Result, error) {
	e, err := engine()
	if err != nil {
		return Result{}, err
	}
	return e.render(src, opts)
}

var engine = sync.OnceValues(func() (*compiler, error) {
	ctx := context.Background()
	rt := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfig())
	mod, err := rt.CompileModule(ctx, wasm)
	if err != nil {
		return nil, fmt.Errorf("diagram: compile ondine: %w", err)
	}
	return &compiler{rt: rt, mod: mod}, nil
})

// compiler serializes calls into one module instance; Ondine's allocator is
// reset at the start of every render.
type compiler struct {
	rt  wazero.Runtime
	mod wazero.CompiledModule

	mu   sync.Mutex
	inst api.Module // nil until first use, and again after a trap
}

type wasmOptions struct {
	IDPrefix string  `json:"idPrefix,omitempty"`
	FontSize float64 `json:"fontSize,omitempty"`
}

func (c *compiler) render(src string, opts Options) (Result, error) {
	var optJSON []byte
	if opts != (Options{}) {
		b, err := json.Marshal(wasmOptions(opts))
		if err != nil {
			return Result{}, fmt.Errorf("diagram: options: %w", err)
		}
		optJSON = b
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	ctx := context.Background()
	if c.inst == nil {
		inst, err := c.rt.InstantiateModule(ctx, c.mod, wazero.NewModuleConfig().WithName(""))
		if err != nil {
			return Result{}, fmt.Errorf("diagram: instantiate ondine: %w", err)
		}
		c.inst = inst
	}
	res, err := c.call(ctx, src, optJSON)
	if err != nil {
		// A trap may leave the instance's memory inconsistent; start afresh.
		_ = c.inst.Close(ctx)
		c.inst = nil
		return Result{}, err
	}
	return res, nil
}

func (c *compiler) call(ctx context.Context, src string, opts []byte) (Result, error) {
	inst := c.inst
	if _, err := inst.ExportedFunction("reset").Call(ctx); err != nil {
		return Result{}, fmt.Errorf("diagram: reset: %w", err)
	}
	// Source and options share one allocation, as in Ondine's own glue.
	n := len(src) + len(opts)
	out, err := inst.ExportedFunction("alloc").Call(ctx, uint64(n))
	if err != nil {
		return Result{}, fmt.Errorf("diagram: alloc: %w", err)
	}
	at := api.DecodeU32(out[0])
	mem := inst.Memory()
	if !mem.WriteString(at, src) || !mem.Write(at+uint32(len(src)), opts) {
		return Result{}, errors.New("diagram: input out of bounds")
	}
	out, err = inst.ExportedFunction("render").Call(ctx,
		api.EncodeU32(at), uint64(len(src)), api.EncodeU32(at+uint32(len(src))), uint64(len(opts)),
		api.EncodeF64(math.NaN()))
	if err != nil {
		return Result{}, fmt.Errorf("diagram: render: %w", err)
	}
	return decode(mem, api.DecodeU32(out[0]))
}

// decode reads a result: a status byte, then fields that are each a
// little-endian u32 length and its bytes.
func decode(mem api.Memory, at uint32) (Result, error) {
	r := reader{mem: mem, at: at}
	status := r.bytes(1)
	if r.err != nil {
		return Result{}, r.err
	}
	if status[0] == 1 {
		e := &RenderError{Code: r.text(), Type: r.text()}
		e.Line = int(r.u32())
		e.Column = int(r.u32())
		e.Snippet = r.text()
		e.Message = r.text()
		if r.err != nil {
			return Result{}, r.err
		}
		return Result{}, e
	}
	res := Result{Type: r.text(), Width: r.f64(), Height: r.f64()}
	links := r.u32()
	for range links {
		r.field() // href
		r.field() // id
		r.field() // internal
		if r.err != nil {
			return Result{}, r.err
		}
	}
	res.SVG = r.text()
	if r.err != nil {
		return Result{}, r.err
	}
	return res, nil
}

type reader struct {
	mem api.Memory
	at  uint32
	err error
}

func (r *reader) bytes(n uint32) []byte {
	if r.err != nil {
		return nil
	}
	b, ok := r.mem.Read(r.at, n)
	if !ok {
		r.err = errors.New("diagram: result out of bounds")
		return nil
	}
	r.at += n
	return b
}

func (r *reader) field() []byte {
	n := r.bytes(4)
	if r.err != nil {
		return nil
	}
	return r.bytes(binary.LittleEndian.Uint32(n))
}

func (r *reader) text() string { return string(r.field()) }

func (r *reader) u32() uint32 {
	b := r.field()
	if r.err == nil && len(b) != 4 {
		r.err = errors.New("diagram: malformed result")
	}
	if r.err != nil {
		return 0
	}
	return binary.LittleEndian.Uint32(b)
}

func (r *reader) f64() float64 {
	b := r.field()
	if r.err == nil && len(b) != 8 {
		r.err = errors.New("diagram: malformed result")
	}
	if r.err != nil {
		return 0
	}
	return math.Float64frombits(binary.LittleEndian.Uint64(b))
}
