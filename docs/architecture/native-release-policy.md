# Protected production release gate (experimental)

For production namespaces with separate release publishing and deployment
responsibilities, use `luncur native-policy render`. This opt-in bundle uses
[Kubernetes ValidatingAdmissionPolicy](https://kubernetes.io/docs/reference/access-authn-authz/validating-admission-policy/)
(stable in Kubernetes 1.30+), scoped to one named namespace. The API server
evaluates the policy in process. There is no Luncur admission webhook, approval
database, external session store, or additional controller.

## Install

Install the native Application and Release CRDs and provision a dedicated
workload namespace first. Choose **distinct**, non-system Kubernetes groups
from your trusted identity provider. Do not give publishers and approvers the
same groups. Review this example and replace the placeholder group names and
registry path before use:

```sh
luncur native-policy render acme-prod \
  --publisher-group=oidc:acme-release-publishers \
  --approver-group=oidc:acme-production-approvers \
  --registry-prefix=registry.example.com/acme/ > production-policy.yaml

kubectl apply -f production-policy.yaml
kubectl get validatingadmissionpolicy,validatingadmissionpolicybinding
kubectl get validatingadmissionpolicy luncur-release-application.acme-prod -o yaml
kubectl get validatingadmissionpolicy luncur-release-artifact.acme-prod -o yaml
```

This requires a cluster administrator; neither emitted Role can modify the
policy/binding or namespace. Check `status.typeChecking.expressionWarnings`
and test both permitted and rejected operations with real scoped identities
before deploying any workload. Kubernetes observes bindings asynchronously.
Do not rely on the gate until negative dry-run probes confirm enforcement.
Only administer these cluster-scoped resources from trusted GitOps/cluster
administration. The generator does not contact Kubernetes.

Multiple `--registry-prefix` flags support up to 16 exact registry/repository
prefixes, ending in `/`. For example, `registry.example.com/acme/` allows
`registry.example.com/acme/web@sha256:…` but not
`registry.example.com.evil/acme/web@sha256:…` or `registry.example.com/acme-old/web@sha256:…`.
Prefer team-specific prefixes over allowing an entire registry.

## Workflow

1. A publisher builds and independently verifies an image, uploads the image,
   SBOM, attestations and logs to external storage, then creates an immutable
   Release with the actual digest and artifact references.
2. An approver reviews the Release and evidence, then creates the Application
   selecting the Release's name and UID or uses `native-release promote` to
   change the selected Release. Re-selecting an older Release rolls back
   its image. The approver may edit other Application desired state and
   delete old Releases after archive and reference checks.
3. The operator watches the Application and reconciles as usual; its status
   writes are excluded from the gate. Neither user's role permits direct
   Deployment, Pod, Secret, RBAC or policy mutations.

| Operation | Publisher group only | Approver group only |
| --- | --- | --- |
| Read Releases, Applications and Deployments | Yes | Yes |
| Create a Release with approved prefix | Yes | No |
| Create, edit, scale, delete or roll back Application | No | Yes (select Release, not direct image) |
| Delete a Release | No | Yes |
| Modify policy / status / native workload directly | No | No |

The admission guard still rejects prohibited writes if another namespaced
Role accidentally grants broader Application/Release permissions. An identity
with both groups is denied release publishing and Application mutations.
A namespace already being deleted can have its Application/Release objects
removed so lifecycle cleanup is not blocked. Namespace deletion and policy
modification must remain administrator-only.

This is **role-separated release promotion**, not a transactional two-person
approval queue. It does not authenticate screenshots or attestations, enforce
the same human's identity over group changes, check whether a publisher is
also an approver under another identity, or provide an approval history
database. Protect identity mapping and enable authenticated Kubernetes audit
logging for admitted changes and rejected requests; forward audit events to
your organization's external retention system. Policy violations are marked
with Deny and Audit; actual audit persistence requires an audit policy/backend
on the Kubernetes API server.

The gate checks registry prefix and the existing immutable Release digest
schema; it does **not** verify the image's cryptographic signature or the
contents of SBOM/provenance. Use an administrator-maintained image signature
admission system and registry controls where required. It does not cover
direct workload creation by privileged cluster users, data exfiltration,
Pod network access, or bypasses by administrators who can edit the gate.

Existing Applications using direct images need to be migrated to valid
Release references before enabling this gate. Other namespaces are
unaffected. A native Build operator service account does not have the
publisher group's identity; keep it in a build namespace and have a
separately authenticated publishing pipeline create production Releases.
Do not bind the group to all service accounts.

## Verification

The PR Kind scenario installs the generated policies and group roles, waits
for successful type checking and enforcement, confirms prefix and direct-image
bypass rejection, checks that an overprivileged publisher still cannot mutate
or delete Applications, and exercises approved publishing/promotions. The
same direct-image Application is admitted in an unrelated namespace. The
policy scope, validation and rendering are also unit-tested. Test production
OIDC mappings, signature admission and external audit retention independently.
