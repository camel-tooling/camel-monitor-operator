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

package v1alpha1

const (
	Metric_app_info                        = "app_info"
	Metric_camel_exchanges_last_timestamp  = "camel_exchanges_last_timestamp"
	Metric_camel_exchanges_total           = "camel_exchanges_total"
	Metric_camel_exchanges_failed_total    = "camel_exchanges_failed_total"
	Metric_camel_exchanges_succeeded_total = "camel_exchanges_succeeded_total"
	Metric_camel_exchanges_inflight        = "camel_exchanges_inflight"

	Metric_system_cpu_usage   = "process_cpu_usage"
	Metric_jvm_memory_used    = "jvm_memory_used_bytes"
	Metric_jvm_memory_max     = "jvm_memory_max_bytes"
	Metric_process_files_open = "process_files_open_files"
	Metric_process_files_max  = "process_files_max_files"
)
