This document is a discussion draft. I’d really appreciate any feedback.

I plan to follow the official KEP format when drafting the KEP.

## Abstract

This proposal explores a standardized interface for Kubernetes clients to communicate available interaction channels and permitted interaction behaviors to exec credential plugins, based on their execution environment and the circumstances of each invocation.

The main goal is to improve the authentication experience of GUI clients while preserving existing behavior in Machine-to-Machine (M2M) authentication use cases.

Introducing new authentication methods or modifying related specifications, such as the Cluster Inventory API, is outside the scope of this proposal.

## Current Situation

[KEP-541: External credential providers](https://www.kubernetes.dev/resources/keps/541/) enabled Kubernetes clients to obtain credentials through external commands (exec credential plugins) specified in `ExecConfig`.

Today, various consumers, including kubectl, Argo CD, MultiKueue, and Headlamp, support this mechanism. Furthermore, [KEP-4322: ClusterProfile API](https://www.kubernetes.dev/resources/keps/4322/) builds on this mechanism to provide a common approach to accessing multiple clusters.

Authentication commands can perform various operations, such as opening a browser, requesting MFA codes via stdin, or presenting device codes via stderr. Even when the same command is used, a refresh request may be sufficient in some cases, while user interaction may be required in others.

## Problems

Apart from the handling of stdin, the current specification provides no standard mechanism for clients to communicate which interaction behaviors are supported or permitted based on their capabilities and the circumstances of each invocation.

### 1. Unintended interactive authentication in GUI clients

In GUI clients, background connections to clusters can trigger unwanted authentication windows.

These problems have been reported in Headlamp ([#7879](https://github.com/kubernetes-sigs/headlamp/issues/7879), [#7933](https://github.com/kubernetes-sigs/headlamp/issues/7933)), along with redirect port conflicts caused by concurrent authentication flows ([#7593](https://github.com/kubernetes-sigs/headlamp/issues/7593)).

Several approaches have been implemented or proposed, including restricting automatic connections ([#6169](https://github.com/kubernetes-sigs/headlamp/pull/6169), [#7933](https://github.com/kubernetes-sigs/headlamp/issues/7933)) and serializing requests ([#7595](https://github.com/kubernetes-sigs/headlamp/pull/7595)).

However, restricting automatic connections also prevents opportunities to obtain or refresh credentials without user interaction. Serializing requests does not prevent unintended interactive authentication itself.

### 2. Authentication flows waiting for unsupported user interactions

An authentication command may output a device code to stderr and wait for the user to complete authentication. If the client cannot present this output to the user, the authentication process may remain blocked. This problem has been reported in Headlamp when using Azure kubelogin ([#5148](https://github.com/kubernetes-sigs/headlamp/issues/5148)).

Similar problems may arise in environments where user interaction is not expected, such as controllers and CI/CD systems.

## Proposal

As a potential solution, I would like to explore extending the `ExecCredential` API.

Currently, clients pass an `ExecCredential` object to authentication commands through the `KUBERNETES_EXEC_INFO` environment variable, with `spec.interactive` indicating whether stdin is available.

What if we extended this mechanism to communicate both the availability of interaction channels and permission to request user interaction through them?

```jsonc
{
  "apiVersion": "client.authentication.k8s.io/v1",
  "kind": "ExecCredential",
  "spec": {
    "interactive": true,
    "allowedInteractions": {
      "useStdin": true,          // Stdin is available for use.
      "promptViaStdin": true,    // Request user input via stdin.
      "displayStderr": true,     // Stderr is presented to the user.
      "promptViaStderr": true,   // Request user actions via stderr.
      "openExternalGUI": true    // Launch external GUI applications.
    }
  }
}
```

The existing `interactive` field would be retained for backward compatibility, with `useStdin` having the same semantics. The field names and their exact semantics are illustrative at this stage.

Authentication commands supporting this mechanism would avoid authentication flows that involve disallowed behaviors, instead selecting an alternative authentication method or returning an appropriate error.

### Example Use Cases

Even within the same client, these values could vary depending on the circumstances of each invocation.

| Field | Automated authentication | Interactive authentication in Headlamp | Interactive authentication in kubectl |
|---|---|---|---|
| `useStdin` | false | false | true |
| `promptViaStdin` | false | false | true |
| `displayStderr` | false | false | true |
| `promptViaStderr` | false | false | true |
| `openExternalGUI` | false | true | true |

- **Automated authentication:** Controllers such as those in Argo CD and MultiKueue, CI/CD systems, and background credential refreshes in Headlamp could permit only authentication flows that do not require user interaction.
- **Interactive authentication in Headlamp:** Browser-based authentication could be permitted when the user explicitly requests re-authentication, while disallowing interaction behaviors that Headlamp does not support.
- **Interactive authentication in kubectl:** All interaction behaviors could be permitted when kubectl is run from an interactive terminal in an environment where GUI applications are available and stdin can be passed to the plugin.

When using the Cluster Inventory API, these values could also be determined by consumers at runtime, without requiring changes to the ClusterProfile specification.

## Expected Benefits

This mechanism could help prevent unintended interactive authentication, avoid authentication processes becoming blocked while waiting for unsupported interactions, and improve kubeconfig interoperability across different Kubernetes clients.

I also believe this design offers the following advantages:

- **Minimal changes to the existing specification.** The kubeconfig structure could remain unchanged, and the responsibility for selecting an authentication flow would remain with the authentication command.
- **A standardized interface.** Similar mechanisms could be implemented using command-specific arguments or `spec.cluster.config`. However, there is value in standardizing this interface as part of the `ExecCredential` API, in line with the vendor-neutral design of KEP-541.
- **A common vocabulary.** Clients and authentication commands could describe the interaction capabilities they provide or require using a shared set of terms. This could make it easier to assess compatibility and serve as development milestones for clients aiming to support a wider range of authentication flows.
