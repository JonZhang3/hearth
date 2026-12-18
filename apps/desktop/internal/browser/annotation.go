package browser

import _ "embed"

// AnnotationEditor runs only in the document's dedicated isolated world.
// The host owns the commands which attach its output to a Chat.
//
//go:embed annotation.js
var AnnotationEditor string

//go:embed annotation.css
var AnnotationStyles string

//go:embed annotation_drawing.js
var AnnotationDrawing string

// AnnotationComponents is a function declaration that reports the components
// that rendered its receiver, for the page's own world.
//
//go:embed annotation_components.js
var AnnotationComponents string
