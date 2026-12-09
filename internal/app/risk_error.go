package app

import "errors"

func fmtError(s string) error { return errors.New(s) }
