// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

// Package idpsetup serves the console's Sign-in setup card (#1007): what an
// environment's IdP must hold for a project when that IdP is its admin's
// (`environment.idp.objects: imported`), and what a person hands AE back.
//
// Triggers: get-idp-setup, put-idp-setup-objects, confirm-idp-setup-addresses.
//
// The org is taken from the tenant fence (tenant.BoundOrgFromContext), as the
// rolespanel slice takes it, the project from the path, and the environment from
// the query; a request that names none means the project's first environment.
package idpsetup
