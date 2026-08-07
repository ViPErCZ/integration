package main

import (
	"fmt"

	"integrace.local"
	"integrace.local/adapters/genericxml"
	"integrace.local/adapters/moneys5"
	"integrace.local/adapters/onix"
	"integrace.local/adapters/pohoda"
)

// registry is the single place where adapters are wired into the CLI.
// Adding an adapter = one import + one line here.
var registry = []integrace.Factory{
	genericxml.Factory(),
	moneys5.Factory(),
	onix.Factory(),
	pohoda.Factory(),
}

func findFactory(name string) (integrace.Factory, error) {
	for _, f := range registry {
		if f.Name == name {
			return f, nil
		}
	}
	return integrace.Factory{}, fmt.Errorf("unknown adapter %q (run 'integrace adapters' for the list)", name)
}
