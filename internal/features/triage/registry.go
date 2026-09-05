package triage

// Registry returns deterministic classifiers in explicit precedence order.
func Registry() []Classifier {
	return []Classifier{
		unsupportedSnapcraftBaseClassifier{},
		configurationClassifier{},
		repositoryClassifier{},
		platformClassifier{},
		pagesClassifier{},
		codeloadClassifier{},
		snapcraftServiceClassifier{},
		launchpadClassifier{},
		transportClassifier{},
		buildDiagnosticClassifier{},
		remoteBuildClassifier{},
	}
}
