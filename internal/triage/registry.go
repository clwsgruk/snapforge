package triage

// Registry returns every deterministic rule in a stable display order. Resolution
// evaluates all rules; this order cannot suppress a conflicting diagnosis.
func Registry() []Rule {
	return []Rule{
		unsupportedSnapcraftBaseClassifier{},
		lxdClassifier{},
		copilotClassifier{},
		retiredActionClassifier{},
		architectureClassifier{},
		desktopClassifier{},
		githubTimeoutClassifier{},
		platformClassifier{},
		pagesClassifier{},
		pagesStateClassifier{},
		codeloadClassifier{},
		githubReleaseLookupClassifier{},
		releaseSelectionClassifier{},
		snapcraftServiceClassifier{},
		snapcraftBadRequestClassifier{},
		snapcraftUnknownClassifier{},
		launchpadGitClassifier{},
		launchpadCloneProxyClassifier{},
		launchpadArchiveClassifier{},
		transportClassifier{},
		buildDiagnosticClassifier{},
		remoteBuildRequestClassifier{},
		remoteBuildPushClassifier{},
		gitFetchEOFClassifier{},
		remoteBuildClassifier{},
	}
}
