//go:build !windows

package rdesk

// ClipboardSeq is unknown here: the clipboard is compared by its text.
func ClipboardSeq() uint32 { return 0 }
