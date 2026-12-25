package plugin

import (
	"fmt"
	"sort"
	"sync"
)

var (
	regMu sync.Mutex
	reg   = map[string]func() Plugin{}
)

// Register adds a plugin factory to the compiled-in registry. It panics on
// duplicate names; call from package init().
func Register(factory func() Plugin) {
	p := factory()
	name := p.Descriptor().Name
	if name == "" {
		panic("plugin.Register: empty plugin name")
	}
	regMu.Lock()
	defer regMu.Unlock()
	if _, dup := reg[name]; dup {
		panic(fmt.Sprintf("plugin.Register: duplicate plugin %q", name))
	}
	reg[name] = factory
}

// Get instantiates a registered plugin by name.
func Get(name string) (Plugin, bool) {
	regMu.Lock()
	defer regMu.Unlock()
	f, ok := reg[name]
	if !ok {
		return nil, false
	}
	return f(), true
}

// Names returns registered plugin names sorted alphabetically.
func Names() []string {
	regMu.Lock()
	defer regMu.Unlock()
	out := make([]string, 0, len(reg))
	for n := range reg {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// List returns descriptors of all registered plugins ordered by Order then name.
func List() []Descriptor {
	regMu.Lock()
	defer regMu.Unlock()
	out := make([]Descriptor, 0, len(reg))
	for _, f := range reg {
		out = append(out, f().Descriptor())
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Order != out[j].Order {
			return out[i].Order < out[j].Order
		}
		return out[i].Name < out[j].Name
	})
	return out
}
