// Package static embeds the CSS, JavaScript, and icons served at /static/.
package static

import "embed"

//go:embed js/*.js js/vendor/*.js css/*.css icons/*.svg icons/*.ico
var FS embed.FS
