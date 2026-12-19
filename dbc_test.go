package dbc_test

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/jba/dbc"
)

func Test(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), dbc.Analyzer, "a", "b", "iface", "ifaceuse")
}
