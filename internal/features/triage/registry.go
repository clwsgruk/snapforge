package triage

// Registry returns deterministic classifiers in explicit precedence order.
func Registry() []Classifier {
	return []Classifier{
		unsupportedSnapcraftBaseClassifier{},
		codeloadClassifier{},
		snapcraftServiceClassifier{},
		launchpadClassifier{},
		remoteBuildClassifier{},
	}
}
