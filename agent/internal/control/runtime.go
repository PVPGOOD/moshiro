package control

import "os"

func init() {
	osStat = func(path string) (any, error) {
		return os.Stat(path)
	}
}
