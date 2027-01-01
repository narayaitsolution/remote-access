package main

import "testing"

func TestDocumentToolsListed(t *testing.T) {
	for _, name := range []string{"get_document", "edit_document", "write_document", "list_documents"} {
		found := false
		for _, tool := range aiTools {
			if tool.Name == name {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("missing tool %s", name)
		}
	}
}
