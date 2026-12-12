// Command dbc runs the dbc analyzer.
package main

import (
	"golang.org/x/tools/go/analysis/singlechecker"

	"github.com/jba/dbc"
)

func main() { singlechecker.Main(dbc.Analyzer) }
