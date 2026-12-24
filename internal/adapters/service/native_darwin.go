//go:build darwin

package service

// nativeLabel is the LaunchAgent label.
const nativeLabel = "com.runfoundry.agent"

// defaultNative manages RunFoundry as a LaunchAgent in the GUI domain.
func defaultNative(stateDir string) (NativeAdapter, error) {
	return newLaunchdAdapter(nativeLabel, stateDir, execRunner{})
}
