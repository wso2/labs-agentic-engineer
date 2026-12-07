/**
 * Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import { createFileRoute } from "@tanstack/react-router";
import { ConfigureCard } from "../../../../../features/deploy/components/ConfigureCard";
import { fromSearch } from "../../../../../features/deploy/model/fromBuild";

// An environment's Configure card, drawn over the Deploy Page. `?from=<version>`
// closes it back to that version's Build card, whose wait linked here (ADR-0006).
export const Route = createFileRoute("/projects/$projectName/deploy/$env/configure")({
  validateSearch: fromSearch,
  component: ConfigureRoute,
});

function ConfigureRoute() {
  const { projectName, env } = Route.useParams();
  const { from } = Route.useSearch();
  return <ConfigureCard projectName={projectName} env={env} from={from} />;
}
