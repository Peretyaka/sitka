package daemon

import (
	"errors"
	"os"
)

func openFD(int) (*os.File, error) { return nil, errors.ErrUnsupported }
