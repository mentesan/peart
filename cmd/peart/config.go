// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"errors"
	"flag"
	"io"
	"os"

	"github.com/mentesan/peart/internal/config"
	"gopkg.in/yaml.v3"
)

// cmdConfig parses the config subcommand's flags and runs runConfig against -config. This is
// docs/security.md section 11's own required command: "o comando que imprime a configuração
// corrente mascara todo valor sensível."
func cmdConfig(args []string) int {
	fs := flag.NewFlagSet("config", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	path := fs.String("config", "/etc/peart/config.yaml", "path to the configuration file")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	return runConfig(*path, os.Stdout, os.Stderr)
}

// runConfig loads path, prints it to out with every sensitive field masked (Config.Masked, never
// the config Load itself returned), then validates it. Printing and validating are deliberately
// two separate steps, in this order: an operator debugging a config file that fails Validate still
// gets to see exactly what was parsed from it, not just an error message naming one missing field
// at a time. A file that fails to load or parse at all has nothing to print, and returns before
// either step; a file that parses but fails Validate is both printed and reported, exit code 1.
func runConfig(path string, out, errOut io.Writer) int {
	cfg, err := config.Load(path)
	if err != nil {
		writef(errOut, "config: %v\n", err)
		return 2
	}

	data, err := yaml.Marshal(cfg.Masked())
	if err != nil {
		writef(errOut, "config: marshal masked config: %v\n", err)
		return 1
	}
	writef(out, "%s", data)

	if err := cfg.Validate(); err != nil {
		writef(errOut, "config: %v\n", err)
		return 1
	}
	return 0
}
