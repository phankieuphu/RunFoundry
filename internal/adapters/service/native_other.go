//go:build unix && !linux && !darwin

package service

// defaultNative reports that this system has no supported native manager.
func defaultNative(string) (NativeAdapter, error) { return unsupportedAdapter{}, nil }
