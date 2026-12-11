/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package generic

import "github.com/konflux-ci/may/pkg/driver/conn"

//go:generate go tool mockgen -source=interfaces_pinger_test.go -destination=mocks/pinger.go -package=mocks

type Pinger interface {
	conn.Pinger
}
