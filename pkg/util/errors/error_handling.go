package error_handling

import "log"

func Check(p string, err error) {
	if err != nil {
		log.Fatalf("%s: %v\n", p, err.Error())
	}
}
