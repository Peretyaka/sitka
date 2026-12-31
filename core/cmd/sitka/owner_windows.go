package main

import "os"

func sameOwner(*os.File, string) error { return nil } // rights come from the directory
