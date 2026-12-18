//go:build bundled

package image

import _ "embed"

//go:embed worker
var executable []byte

func worker() ([]byte, error) { return executable, nil }
