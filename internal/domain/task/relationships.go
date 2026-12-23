package task

// RelationshipLabels returns the forward label (from -> to) and the inverse
// label seen from the other end. Unknown custom types fall back to their key.
func RelationshipLabels(typeKey string) (forward, inverse string) {
	switch typeKey {
	case RelParentChild:
		return "parent of", "child of"
	case RelBlocks:
		return "blocks", "blocked by"
	case RelDependsOn:
		return "depends on", "depended on by"
	case RelRelated:
		return "relates to", "relates to"
	case RelDuplicates:
		return "duplicates", "duplicated by"
	case RelClones:
		return "clones", "cloned from"
	case RelCausedBy:
		return "caused by", "causes"
	case RelImplements:
		return "implements", "implemented by"
	case RelTests:
		return "tests", "tested by"
	case RelReferences:
		return "references", "referenced by"
	default:
		return typeKey, typeKey
	}
}

// RelationshipSymmetric reports whether the two ends describe the same link.
func RelationshipSymmetric(typeKey string) bool {
	return typeKey == RelRelated
}

// RelationshipRejectsCycle reports whether adding this link must keep the
// graph acyclic. Parent/child is a hierarchy and must stay acyclic too.
// relates_to is deliberately excluded because it is symmetric.
func RelationshipRejectsCycle(typeKey string) bool {
	switch typeKey {
	case RelParentChild, RelBlocks, RelDependsOn, RelDuplicates, RelClones, RelCausedBy:
		return true
	default:
		return false
	}
}
