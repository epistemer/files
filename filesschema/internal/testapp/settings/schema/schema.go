// Package schema is a toy app's configuration, to check that what cfgx
// generates from filesschema's group satisfies files' config interfaces.
package schema

import (
	"github.com/epistemer/cfgx/dsl"

	"github.com/epistemer/files/filesschema"
)

// Files is files' own fragment, with both backends.
var Files = filesschema.Group(filesschema.Local(), filesschema.S3())

// App is the toy app.
var App = dsl.App("toy", "A toy app", Files)

// Serve runs the toy app.
var Serve = dsl.Command("Serve").Uses(Files)
