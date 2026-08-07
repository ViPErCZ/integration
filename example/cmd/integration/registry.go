package main

import (
	"fmt"

	"github.com/ViPErCZ/integration"

	"github.com/ViPErCZ/integration/example/adapters/moneys5"
)

// registry is the single place where adapters are wired into the CLI.
// Adding an adapter = one import + one line here.
var registry = []integration.Factory{
	moneys5.Factory(),
}

func findFactory(name string) (integration.Factory, error) {
	for _, f := range registry {
		if f.Name == name {
			return f, nil
		}
	}
	return integration.Factory{}, fmt.Errorf("unknown adapter %q (run 'integration adapters' for the list)", name)
}
