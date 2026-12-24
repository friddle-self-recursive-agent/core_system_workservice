package main

import (
	"fmt"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflowcontract"
	"io"
	"os"
)

func checkWorkflow(args []string, out, errOut io.Writer) int {
	if len(args) != 3 {
		fmt.Fprintln(errOut, "usage: corectl workflow check ROOT NODES WORKFLOW")
		return 2
	}
	err := compileWorkflow(args[0], args[1], args[2])
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 1
	}
	fmt.Fprintln(out, "strict-v1 OK")
	return 0
}

func compileWorkflow(root, nodes, file string) error {
	c, err := workflowcontract.Load(root, workflowcontract.DefaultRegistry())
	if err != nil {
		return err
	}
	b, err := os.ReadFile(nodes)
	if err != nil {
		return err
	}
	if err = c.AddNodes(b); err != nil {
		return err
	}
	b, err = os.ReadFile(file)
	if err != nil {
		return err
	}
	_, err = c.Compile(b)
	return err
}
