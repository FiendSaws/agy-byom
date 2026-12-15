//go:build !linux && !darwin && !windows

package main

func platformRestartHost(string) restartHost {
	unsupported := func() ([]appInstance, error) { return nil, errRestartUnsupported }
	return restartHost{Find: unsupported}
}
