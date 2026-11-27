package config

import "errors"

// ErrNotPrivate reports a directory whose owner or permissions let another
// principal read credentials or replace the files inside it.
var ErrNotPrivate = errors.New("config: private directory permissions are too broad")

var errNotPrivate = ErrNotPrivate
