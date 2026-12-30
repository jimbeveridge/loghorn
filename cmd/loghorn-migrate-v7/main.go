// Command loghorn-migrate-v7 converts a data folder from schema 6 to schema
// 7, once, into a new folder, and compares the two.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/jimbeveridge/loghorn/internal/duckstore"
	"github.com/jimbeveridge/loghorn/internal/logfile"
)

const usage = `usage: loghorn-migrate-v7 -from DIR -to NEWDIR
       loghorn-migrate-v7 -check -before DIR -after DIR

The first form writes the records of a data folder to a new folder, at schema
7. Stop loghorn serve first. The second compares the two folders. Neither
changes the records of the old folder.

`

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("loghorn-migrate-v7", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usage); fs.PrintDefaults() }
	from := fs.String("from", "", "the data `folder` to convert")
	to := fs.String("to", "", "the new `folder`, missing or empty")
	check := fs.Bool("check", false, "compare two folders instead")
	before := fs.String("before", "", "the `folder` converted (with -check)")
	after := fs.String("after", "", "the new `folder` (with -check)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	convert := *from != "" && *to != "" && !*check && *before == "" && *after == ""
	compare := *before != "" && *after != "" && *check && *from == "" && *to == ""
	if convert == compare || fs.NArg() > 0 {
		fs.Usage()
		return 2
	}
	ok := true
	var err error
	if compare {
		ok, err = duckstore.CheckV7(*before, *after, stdout)
	} else {
		err = convertLocked(*from, *to, stdout)
	}
	if err != nil {
		fmt.Fprintln(stderr, "loghorn-migrate-v7:", err)
	}
	if err != nil || !ok {
		return 1
	}
	return 0
}

// convertLocked converts from under its lock, so no loghorn writes there
// meanwhile. LockDir makes a missing folder, so from must hold a store first.
func convertLocked(from, to string, stdout io.Writer) (err error) {
	if _, err := os.Stat(filepath.Join(from, duckstore.FileName)); err != nil {
		return err
	}
	unlock, err := logfile.LockDir(from)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, unlock()) }()
	return duckstore.ConvertV7(from, to, stdout)
}
