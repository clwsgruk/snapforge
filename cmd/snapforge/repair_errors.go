package main

import "errors"

var (
	errRepairConfiguration       = errors.New("invalid repair configuration")
	errRepairBaseResolution      = errors.New("target default-branch HEAD is invalid")
	errRepairWorkspaceExists     = errors.New("repair workspace must not already exist")
	errRepairCandidateBinding    = errors.New("invalid repair candidate binding")
	errInvalidRepairCommandInput = errors.New("invalid repair request")
)
