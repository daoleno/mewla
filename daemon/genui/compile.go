package genui

import (
	"bytes"
	"compress/gzip"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

// compilerWasm is NSH's TSX compiler (nsh-bundler's compile_module) built to WebAssembly by compiler/build.sh: one
// file for every OS the daemon ships for, run in process.
//
//go:embed compiler.wasm.gz
var compilerWasm []byte

// The compiler: made once (about 2 s the first time on a computer, a moment from the cache after), one compile at a
// time.
var compiler struct {
	once sync.Once
	err  error
	mu   sync.Mutex
	mod  api.Module
}

func compilerCacheDir() string {
	if dir := os.Getenv("MEWLA_CACHE_DIR"); dir != "" {
		return filepath.Join(dir, "genui-compiler")
	}
	if dir, err := os.UserCacheDir(); err == nil {
		return filepath.Join(dir, "mewla", "genui-compiler")
	}
	return ""
}

func startCompiler() error {
	compiler.once.Do(func() {
		ctx := context.Background()
		zr, err := gzip.NewReader(bytes.NewReader(compilerWasm))
		if err != nil {
			compiler.err = err
			return
		}
		bin, err := io.ReadAll(zr)
		if err != nil {
			compiler.err = err
			return
		}
		config := wazero.NewRuntimeConfig()
		if dir := compilerCacheDir(); dir != "" {
			if cache, err := wazero.NewCompilationCacheWithDir(dir); err == nil {
				config = config.WithCompilationCache(cache)
			}
		}
		rt := wazero.NewRuntimeWithConfig(ctx, config)
		cm, err := rt.CompileModule(ctx, bin)
		if err != nil {
			compiler.err = fmt.Errorf("genui compiler: %w", err)
			return
		}
		// What the Rust side links for the browser (wasm-bindgen's hooks, NSH's clocks): never reached by a
		// compile, answered with zeros, the clocks with the time.
		builders := map[string]wazero.HostModuleBuilder{}
		for _, fn := range cm.ImportedFunctions() {
			module, name, _ := fn.Import()
			b, ok := builders[module]
			if !ok {
				b = rt.NewHostModuleBuilder(module)
			}
			results := len(fn.ResultTypes())
			clock := name == "now_ms" || name == "date_now_ms"
			builders[module] = b.NewFunctionBuilder().WithGoModuleFunction(api.GoModuleFunc(func(_ context.Context, _ api.Module, stack []uint64) {
				for i := 0; i < results; i++ {
					stack[i] = 0
				}
				if clock && results > 0 {
					stack[0] = api.EncodeF64(float64(time.Now().UnixMilli()))
				}
			}), fn.ParamTypes(), fn.ResultTypes()).Export(name)
		}
		for _, b := range builders {
			if _, err := b.Instantiate(ctx); err != nil {
				compiler.err = fmt.Errorf("genui compiler: %w", err)
				return
			}
		}
		mod, err := rt.InstantiateModule(ctx, cm, wazero.NewModuleConfig().WithName("compiler"))
		if err != nil {
			compiler.err = fmt.Errorf("genui compiler: %w", err)
			return
		}
		compiler.mod = mod
	})
	return compiler.err
}

// CompileError is a module the compiler refused: Message has the code frame.
type CompileError struct{ Message string }

func (e *CompileError) Error() string { return e.Message }

// compileModule compiles one TSX module (`name` says the syntax) to the ES module NSH runs: TypeScript removed, JSX
// compiled, imports kept. A refusal is a *CompileError.
func compileModule(name, source string) (string, error) {
	if err := startCompiler(); err != nil {
		return "", err
	}
	compiler.mu.Lock()
	defer compiler.mu.Unlock()
	ctx := context.Background()
	mod := compiler.mod
	put := func(b []byte) (uint64, error) {
		res, err := mod.ExportedFunction("alloc").Call(ctx, uint64(len(b)))
		if err != nil {
			return 0, err
		}
		if !mod.Memory().Write(uint32(res[0]), b) {
			return 0, errors.New("genui compiler: out of memory")
		}
		return res[0], nil
	}
	free := func(p uint64, n int) { _, _ = mod.ExportedFunction("dealloc").Call(ctx, p, uint64(n)) }
	np, err := put([]byte(name))
	if err != nil {
		return "", err
	}
	defer free(np, len(name))
	sp, err := put([]byte(source))
	if err != nil {
		return "", err
	}
	defer free(sp, len(source))
	res, err := mod.ExportedFunction("compile").Call(ctx, np, uint64(len(name)), sp, uint64(len(source)))
	if err != nil {
		return "", fmt.Errorf("genui compiler: %w", err)
	}
	ptr, _ := mod.ExportedFunction("result_ptr").Call(ctx)
	n, _ := mod.ExportedFunction("result_len").Call(ctx)
	out, ok := mod.Memory().Read(uint32(ptr[0]), uint32(n[0]))
	if !ok {
		return "", errors.New("genui compiler: result out of range")
	}
	text := string(out)
	if res[0] != 0 {
		return "", &CompileError{Message: text}
	}
	return text, nil
}
