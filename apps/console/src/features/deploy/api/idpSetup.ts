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

import { useMutation, useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { client } from "../../../api/client";
import { apiErrorMessage, ApiRequestError } from "../../../api/errors";
import type { components } from "../../../generated/aep-api";
import { runKeys } from "../../builds/api/runs";
import { deployKeys } from "./deploy";

// The Sign-in setup card's reads and writes (#1007): what an environment's IdP
// must hold when its objects are the admin's, and what a person hands AE.

export type IdpSetupView = components["schemas"]["IdpSetupView"];

/**
 * What the environment's IdP must hold for the project; `applies` is false
 * when AE runs that IdP. `watch` (the open card) reads it again while the
 * addresses wait for a deploy or a confirmation, which a running build
 * changes without a person doing anything here.
 */
export function useIdpSetup(projectName: string, environment: string, { watch = false }: { watch?: boolean } = {}) {
  return useQuery({
    queryKey: deployKeys.idpSetup(projectName, environment),
    queryFn: async () => {
      const { data, error } = await client.GET("/projects/{projectName}/idp-setup", {
        params: { path: { projectName }, query: { environment } },
      });
      if (error || data === undefined) throw new Error(apiErrorMessage(error, "Couldn't load the sign-in setup"));
      return data;
    },
    staleTime: 10_000,
    refetchInterval: (query) => {
      const addresses = query.state.data?.addresses;
      return watch && query.state.data?.applies && addresses && addresses.state !== "confirmed" ? 10_000 : false;
    },
  });
}

// A submit can release a waiting build and changes the logins Try it offers.
function afterSubmit(queryClient: QueryClient, projectName: string, environment: string, view: IdpSetupView) {
  queryClient.setQueryData(deployKeys.idpSetup(projectName, environment), view);
  void queryClient.invalidateQueries({ queryKey: runKeys.all(projectName) });
  void queryClient.invalidateQueries({ queryKey: deployKeys.roles(projectName) });
}

/** A submit refused because the list or the addresses changed since they were read (409). */
export function isStaleSubmit(error: Error | null): boolean {
  return error instanceof ApiRequestError && error.code === "conflict";
}

// A stale submit reads the setup again, so the card shows what changed.
function afterError(queryClient: QueryClient, projectName: string, environment: string, error: Error) {
  if (isStaleSubmit(error)) void queryClient.invalidateQueries({ queryKey: deployKeys.idpSetup(projectName, environment) });
}

/** Hand AE the admin's client ids and test logins, and confirm the list. */
export function useSubmitIdpObjects(projectName: string, environment: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: async (body: components["schemas"]["IdpObjectsSubmission"]) => {
      const { data, error } = await client.PUT("/projects/{projectName}/idp-setup/objects", {
        params: { path: { projectName }, query: { environment } },
        body,
      });
      if (error || data === undefined) throw new ApiRequestError(error, "Couldn't save the sign-in setup");
      return data;
    },
    onSuccess: (view) => afterSubmit(queryClient, projectName, environment, view),
    onError: (error) => afterError(queryClient, projectName, environment, error),
  });
}

/** Confirm the web apps' addresses are on the sign-in client. */
export function useConfirmIdpAddresses(projectName: string, environment: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: async (revision: string) => {
      const { data, error } = await client.POST("/projects/{projectName}/idp-setup/addresses/confirmation", {
        params: { path: { projectName }, query: { environment } },
        body: { revision },
      });
      if (error || data === undefined) throw new ApiRequestError(error, "Couldn't confirm the addresses");
      return data;
    },
    onSuccess: (view) => afterSubmit(queryClient, projectName, environment, view),
    onError: (error) => afterError(queryClient, projectName, environment, error),
  });
}
