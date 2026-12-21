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
	"testing"
)

// KubeRoler is used to define an admin/developer grant permission and switch between the different roles while testing.
// This is required because during test there are certain administrative roles (ie, creating namespace and setting roles in that namespace).
// Each different Kubernetes cluster may require a different set of commands.
type KubeRoler interface {

	// Switch to an admin role.
	SwitchAdmin()

	// Switch to a developer role.
	SwitchDeveloper()

	// Switch to the role used before the test started.
	SwitchPrevious()

	// Install privileges expected by test in a namespace.
	InstallRoles(namespace string)
}

// Type used for a no roles approach.
type noRoler struct {
	t *testing.T
}

func NewNoRoler(t *testing.T) *noRoler {
	return &noRoler{
		t: t,
	}
}

func (n *noRoler) SwitchAdmin() {
}

func (n *noRoler) SwitchDeveloper() {
}

func (n *noRoler) SwitchPrevious() {
}

func (n *noRoler) InstallRoles(namespace string) {
}
