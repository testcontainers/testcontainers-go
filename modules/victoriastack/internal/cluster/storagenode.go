package cluster

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/victoriastack/internal/vmflag"
)

// storageNodeFlag is the name of the array flag listing the storage nodes of
// an insert or select node (vminsert, vmselect, vlinsert, vlselect, vtinsert
// and vtselect). A VictoriaLogs or VictoriaTraces node without it is a
// storage node.
const storageNodeFlag = "storageNode"

// WithStorageNodes returns the option that sets the storage nodes of an
// insert or select node, adding one "-storageNode" flag per address. Each
// address is the "host:port" of a storage node, as reachable from the
// container of the insert or select node.
//
// The option returns an error if no address is given, or if an address is
// empty or blank, has a URL scheme, or contains a comma, whitespace or a
// quote: the components split the flag value on commas, and give quotes a
// special meaning.
func WithStorageNodes(addrs ...string) testcontainers.CustomizeRequestOption {
	return func(req *testcontainers.GenericContainerRequest) error {
		if len(addrs) == 0 {
			return errors.New("at least one storage node address is required")
		}

		args := make([]string, 0, len(addrs))
		for _, addr := range addrs {
			if err := validateStorageAddress(addr); err != nil {
				return err
			}

			args = append(args, "-"+storageNodeFlag+"="+addr)
		}

		return testcontainers.WithCmdArgs(args...)(req)
	}
}

// StorageNodes returns the storage node addresses configured in req (see
// [vmflag.RequestArrayValues]): the comma-separated items of the
// "-storageNode" flags of the command line when it sets the flag, even with
// an empty value, or else, when "-envflag.enable" is enabled, the items of
// the matching environment variable, e.g. "storageNode", even when it is
// empty.
//
// StorageNodes returns an error when no address is configured, or when an
// address is empty or blank, e.g. because of a trailing comma.
func StorageNodes(req *testcontainers.GenericContainerRequest) ([]string, error) {
	nodes := vmflag.RequestArrayValues(req, storageNodeFlag)
	for i, addr := range nodes {
		// VictoriaMetrics unquotes each array item. A comma inside quotes
		// cannot occur in a storage address: its split parts retain quotes
		// and fail validation below.
		if len(addr) >= 2 && addr[0] == '\'' && addr[len(addr)-1] == '\'' {
			nodes[i] = addr[1 : len(addr)-1]
		} else if addr != "" && addr[0] == '"' {
			if value, err := strconv.Unquote(addr); err == nil {
				nodes[i] = value
			}
		}
	}
	if !slices.ContainsFunc(nodes, func(node string) bool { return !isBlank(node) }) {
		return nil, errors.New("storage node is required: use WithStorageNodes")
	}

	for _, addr := range nodes {
		if err := validateStorageAddress(addr); err != nil {
			return nil, err
		}
	}

	return nodes, nil
}

func validateStorageAddress(addr string) error {
	switch {
	case isBlank(addr):
		return errors.New("storage node address must not be empty")
	case strings.Contains(addr, "://"):
		return errors.New("storage node address must be host:port without a URL scheme")
	case strings.ContainsAny(addr, `,"'`) || strings.ContainsFunc(addr, unicode.IsSpace):
		return errors.New("storage node address must not contain a comma, whitespace or a quote")
	}
	return nil
}

// RequireStorageNodes checks the final request of an insert or select node.
var RequireStorageNodes = vmflag.ValidateArgs(func(req *testcontainers.GenericContainerRequest) error {
	_, err := StorageNodes(req)
	return err
})

// RejectStorageNodes checks that a VictoriaLogs or VictoriaTraces storage
// node will store data locally.
var RejectStorageNodes = vmflag.ValidateArgs(func(req *testcontainers.GenericContainerRequest) error {
	if HasStorageNodeFlag(req) {
		return errors.New("a storage node must not set -storageNode")
	}
	return nil
})

// HasStorageNodeFlag reports whether the "-storageNode" flag is set in req in
// any form, including an empty value on the command line or an empty
// environment variable with "-envflag.enable". A VictoriaLogs or
// VictoriaTraces node with the flag set in any of these forms is not a
// storage node.
func HasStorageNodeFlag(req *testcontainers.GenericContainerRequest) bool {
	return vmflag.RequestArrayValues(req, storageNodeFlag) != nil
}

// isBlank reports whether the storage node address is empty or only made of
// whitespace.
func isBlank(addr string) bool {
	return strings.TrimSpace(addr) == ""
}
