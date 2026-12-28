// Command fuzz splits native Go fuzz targets across runners and reports their results.
package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"log"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"time"
)

type target struct {
	dir, pkg, name string
}

const (
	artifacts = "fuzz-results"
	runners   = 8
	workers   = 2
)

// Let Go select the test files, including external tests and build constraints.
// Unlike go test -list ./..., this doesn't compile every package.
func discover() ([]target, error) {
	cmd := exec.Command("go", "list", "-find", "-json=Root,Dir,ImportPath,TestGoFiles,XTestGoFiles", "./...")
	cmd.Stderr = log.Writer()
	data, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var targets []target
	fuzz := regexp.MustCompile(`^Fuzz($|[^\p{Ll}])`)
	dec := json.NewDecoder(bytes.NewReader(data))
	for dec.More() {
		var pkg struct {
			Root, Dir, ImportPath     string
			TestGoFiles, XTestGoFiles []string
		}
		if err := dec.Decode(&pkg); err != nil {
			return nil, err
		}
		dir, err := filepath.Rel(pkg.Root, pkg.Dir)
		if err != nil {
			return nil, err
		}
		for _, file := range append(pkg.TestGoFiles, pkg.XTestGoFiles...) {
			src, err := parser.ParseFile(token.NewFileSet(), filepath.Join(pkg.Dir, file), nil, parser.SkipObjectResolution)
			if err != nil {
				return nil, err
			}
			for _, decl := range src.Decls {
				if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fuzz.MatchString(fn.Name.Name) {
					targets = append(targets, target{filepath.ToSlash(dir), pkg.ImportPath, fn.Name.Name})
				}
			}
		}
	}
	if len(targets) == 0 {
		return nil, errors.New("no Go fuzz targets found")
	}
	slices.SortFunc(targets, func(a, b target) int {
		return cmp.Or(cmp.Compare(a.dir, b.dir), cmp.Compare(a.name, b.name))
	})
	for i := 1; i < len(targets); i++ {
		if targets[i] == targets[i-1] {
			return nil, fmt.Errorf("duplicate fuzz target: %s/%s", targets[i].pkg, targets[i].name)
		}
	}
	return targets, nil
}

// Keep nearby targets together for build reuse, even when one package spans runners.
func split(targets []target) [][]target {
	const perRunner = 10 * workers
	n := min(runners, (len(targets)+perRunner-1)/perRunner)
	batches := make([][]target, n)
	for i := range n {
		batches[i] = targets[i*len(targets)/n : (i+1)*len(targets)/n]
	}
	return batches
}

// Share ten minutes of exploration per worker. Compilation and minimizing
// failures take additional time.
func fuzzTime(targets int) time.Duration {
	const budget = 10 * time.Minute * runners * workers
	return min(time.Minute, budget/time.Duration(targets))
}

func (t target) logfile() string {
	return path.Join("fuzz-logs", t.dir, t.name+".json")
}

func (t target) corpus() string {
	return path.Join(t.dir, "testdata/fuzz", t.name)
}

func (t target) run(duration time.Duration) error {
	logfile := filepath.Join(artifacts, t.logfile())
	if err := os.MkdirAll(filepath.Dir(logfile), 0o755); err != nil {
		return err
	}
	f, err := os.Create(logfile)
	if err != nil {
		return err
	}
	defer f.Close()
	ctx, cancel := context.WithTimeout(context.Background(), duration+5*time.Minute)
	defer cancel()
	// #nosec G204 -- Both the package and function identifier come from the Go toolchain.
	cmd := exec.CommandContext(ctx, "go", "test", "-json", "-run=^$", "-fuzz=^"+t.name+"$",
		"-fuzztime="+duration.String(), "-fuzzminimizetime=2s", "-parallel=2", "./"+t.dir)
	cmd.Stdout, cmd.Stderr = f, log.Writer()
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s/%s: %w", t.dir, t.name, errors.Join(err, t.saveInput(f)))
	}
	return nil
}

// Only a new reproducer needs to travel with the log. Existing seeds are
// already in the checkout where the developer will replay the failure.
func (t target) saveInput(log *os.File) error {
	if _, err := log.Seek(0, io.SeekStart); err != nil {
		return err
	}
	r := t.read(log)
	if !r.generated {
		return nil
	}
	dir := filepath.Join(artifacts, t.corpus())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.Link(filepath.Join(t.corpus(), r.seed), filepath.Join(dir, r.seed))
}

func run(batch []target, duration time.Duration) error {
	var wg sync.WaitGroup
	errs := make([]error, len(batch))
	jobs := make(chan int)
	for range workers {
		wg.Go(func() {
			for i := range jobs {
				errs[i] = batch[i].run(duration)
			}
		})
	}
	for i := range batch {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	return errors.Join(errs...)
}

func main() {
	log.SetFlags(0)
	matrix := flag.Bool("matrix", false, "write the runner matrix to GitHub Actions")
	batch := flag.Int("batch", 0, "run this batch (1-based)")
	duration := flag.Duration("time", 0, "override the fuzz time per target")
	report := flag.String("report", "", "summarize the downloaded artifacts")
	flag.Parse()
	targets, err := discover()
	if err != nil {
		log.Fatal(err)
	}
	batches := split(targets)
	if *duration == 0 {
		*duration = fuzzTime(len(targets))
	}
	out := os.Stdout //nolint:forbidigo // GitHub Actions reads the matrix or Markdown from stdout.
	switch {
	case *matrix:
		ids := make([]int, len(batches))
		for i := range ids {
			ids[i] = i + 1
		}
		fmt.Fprint(out, "batches=")
		err = json.NewEncoder(out).Encode(ids)
	case *report != "":
		err = summary(out, os.DirFS(*report), batches, os.Getenv("GITHUB_RUN_ID"))
	case *batch > 0 && *batch <= len(batches) && *duration > 0:
		err = run(batches[*batch-1], *duration)
	default:
		log.Fatal("usage: fuzz -matrix | -batch N [-time 1m] | -report DIR")
	}
	if err != nil {
		log.Fatal(err)
	}
}
