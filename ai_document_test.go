package main

import "testing"

func TestDocumentToolsListed(t *testing.T) {
	for _, name := range []string{"get_document", "edit_document", "write_document", "propose_edits", "list_documents", "latex_project", "latex_build", "search_papers"} {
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
