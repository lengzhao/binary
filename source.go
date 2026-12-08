package binary

import "embed"

//go:embed encoder.go decoder.go tags.go types.go strict.go go.mod LICENSE
var sources embed.FS

// SourceFiles returns the module's production codec sources and module metadata.
// Keys are relative filenames with no application-specific directory prefix.
// Consumers can materialize these files for hermetic or offline builds. Each
// invocation returns an independent map; the codec does not depend on this helper.
func SourceFiles() map[string]string {
	files := make(map[string]string, 7)
	for _, name := range []string{"encoder.go", "decoder.go", "tags.go", "types.go", "strict.go", "go.mod", "LICENSE"} {
		data, err := sources.ReadFile(name)
		if err != nil {
			panic(err)
		}
		files[name] = string(data)
	}
	return files
}
