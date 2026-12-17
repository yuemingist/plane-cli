//go:build local_readonly

package skillassets

import "embed"

//go:embed LICENSE VERSION skills/local-v1/readonly
var embedded embed.FS
