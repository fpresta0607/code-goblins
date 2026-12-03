package uninstall

import "os"

// appData is the folder of the user's roaming settings, %APPDATA%.
func appData() (string, error) {
	return os.Getenv("APPDATA"), nil
}
