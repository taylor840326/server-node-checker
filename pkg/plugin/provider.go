package plugin

// Provider resolves check plugins by name and lists their descriptors. The
// production implementation is backed by the plugin repository manager
// (pkg/pluginrepo); tests may use the compiled-in registry via DefaultProvider.
type Provider interface {
	Get(name string) (Plugin, bool)
	List() []Descriptor
}

// Binary describes one platform-specific plugin executable on the local
// control host (downloaded from a plugin repository release).
type Binary struct {
	Path     string
	SHA256   string
	FileName string
}

// BinaryProvider is implemented by runtime-loaded (external) plugins: it maps
// the target node's platform (e.g. "linux/arm64") to the local cached binary
// that the runner distributes to that node and executes there.
type BinaryProvider interface {
	Binary(platform string) (Binary, bool)
}

// DefaultProvider adapts the compiled-in registry to Provider.
func DefaultProvider() Provider { return defaultProvider{} }

type defaultProvider struct{}

func (defaultProvider) Get(name string) (Plugin, bool) { return Get(name) }
func (defaultProvider) List() []Descriptor             { return List() }

// ProviderOf returns p, or the compiled-in registry when p is nil.
func ProviderOf(p Provider) Provider {
	if p == nil {
		return DefaultProvider()
	}
	return p
}
