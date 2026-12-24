//go:build linux

package service

// defaultNative manages RunFoundry as the systemd user unit runfoundry.service.
func defaultNative(stateDir string) (NativeAdapter, error) {
	return newSystemdAdapter("runfoundry", execRunner{})
}
