//go:build integration
// +build integration

/*
Licensed to the Apache Software Foundation (ASF) under one or more
contributor license agreements.  See the NOTICE file distributed with
this work for additional information regarding copyright ownership.
The ASF licenses this file to You under the Apache License, Version 2.0
(the "License"); you may not use this file except in compliance with
the License.  You may obtain a copy of the License at

   http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package roles

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Type used for Minikube.
type minikubeRoler struct {
	// currentContext is used to store the context name when the test starts in order
	// to revert it when test completes.
	currentContext string
	t              *testing.T
}

func NewMinikubeRoler(t *testing.T) *minikubeRoler {
	current := actualContextUser(t)
	return &minikubeRoler{
		currentContext: current,
		t:              t,
	}
}

func (mk *minikubeRoler) SwitchAdmin() {
	mk.switchAny("minikube")
}

func (mk *minikubeRoler) SwitchDeveloper() {
	mk.switchAny("developer")
}

func (mk *minikubeRoler) SwitchPrevious() {
	mk.switchAny(mk.currentContext)
}

func (mk *minikubeRoler) switchAny(name string) {
	err := mk.expectSucceed(exec.Command(
		"kubectl",
		"config",
		"use-context",
		name,
	),
	)

	if err != nil {
		mk.t.Fatalf("Error while switching privilege context: %v", err)
	}
}

func (mk *minikubeRoler) expectSucceed(cmd *exec.Cmd) error {
	output, err := cmd.CombinedOutput()

	if err != nil {
		mk.t.Errorf(
			"Command failed: %s\nError: %v\nOutput:\n%s",
			cmd.String(),
			err,
			string(output),
		)
	}

	return err
}

func (mk *minikubeRoler) InstallRoles(namespace string) {
	_, filename, _, _ := runtime.Caller(0)
	basePath := filepath.Dir(filename)
	rolesFile := filepath.Join(basePath, "files", "developer-roles.yaml")

	err := mk.expectSucceed(exec.Command(
		"kubectl",
		"apply",
		"-f",
		rolesFile,
		"-n",
		namespace,
	),
	)

	if err != nil {
		mk.t.Fatalf("Error while setting namespace developer roles: %v", err)
	}
}

func actualContextUser(t *testing.T) string {
	cmd := exec.Command(
		"kubectl",
		"config",
		"current-context",
	)

	output, err := cmd.CombinedOutput()

	if err != nil {
		t.Fatalf(
			"Command failed: %s\nError: %v\nOutput:\n%s",
			cmd.String(),
			err,
			string(output),
		)
	}

	return strings.TrimSuffix(string(output), "\n")

}
