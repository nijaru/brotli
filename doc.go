// Package brotli compresses and decompresses Brotli data in pure Go.
//
// Use [Encode] and [Decode] for byte slices, or [NewWriter] and [NewReader]
// for streams. Close the writer to finish a stream. A reader decodes
// concatenated Brotli members.
//
// For untrusted input, use [DecodeWithLimits] or [NewReaderWithLimits] to
// bound both decoded output and the history window.
package brotli
