// Package runexport derives the export model of one run (F3.7, ADR-0075) from
// its events and a node-type map. Build is a pure function: it reads no file,
// imports no store or runtime package and emits no event. Serialisation
// (JSON, CSV) is added on top of this model by later tasks.
//
// Unknown is never zero: a value that was not recorded, or failed validation,
// is a nil pointer or an empty string in the model, never a 0.
//
// Only metadata is carried. Log text, recorded values (except the validated
// usage members), diffs, approval prompts and comments never enter the model.
package runexport
