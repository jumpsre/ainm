//go:build !ainm_kernel

package main

func packagedKernel(string) (string, string, error) { return "", "", errNoKernel }
