package tools

// Operation names the API route behind an operation, for tests outside the package.
func Operation(id string) (method, path string) { return operations[id].method, operations[id].path }

func OperationIDs() []string {
	ids := make([]string, 0, len(operations))
	for id := range operations {
		ids = append(ids, id)
	}
	return ids
}
