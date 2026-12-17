//go:build local_controlled

package skillassets

import "embed"

//go:embed LICENSE VERSION skills/local-v1/controlled
var embedded embed.FS
