// Command fibonacci serves a PHP page that computes Fibonacci numbers by
// naive recursion twice: in PHP, and in Go through a PHP extension written
// in Go. It shows both results and timings with var_dump, as text/plain.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"time"

	"github.com/mpyw/gophper"
	"github.com/mpyw/gophper/server"
)

func fib(n int) int {
	if n < 2 {
		return n
	}
	return fib(n-1) + fib(n-2)
}

// extension declares go_fib(int $n): int.
func extension() *gophper.Extension {
	ext := gophper.NewExtension("fibonacci")
	ext.Func("go_fib", fib).Params("n")
	return ext
}

func main() {
	listen := flag.String("listen", "127.0.0.1:8080", "address to listen on")
	root := flag.String("root", "fibonacci", "the directory of index.php")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, *listen, *root); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, listen, root string) (err error) {
	root, err = filepath.Abs(root)
	if err != nil {
		return err
	}
	engine, err := gophper.NewEngine(ctx, gophper.EngineConfig{})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, engine.Close(context.Background())) }()

	h, err := server.NewHTTPHandler(engine, server.HTTPConfig{
		PHPConfig: server.PHPConfig{Extensions: []*gophper.Extension{extension()}},
		Root:      root,
	})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, h.Close()) }()
	return serve(ctx, listen, h)
}

// serve runs an HTTP server until ctx is done, then shuts it down.
func serve(ctx context.Context, listen string, h http.Handler) error {
	srv := &http.Server{Addr: listen, Handler: h, ReadHeaderTimeout: 10 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Printf("listening on http://%s/?n=27", listen)
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}
