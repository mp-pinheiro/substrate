package comments

import (
	"testing"

	"github.com/mp-pinheiro/substrate/internal/config"
)

func TestKubernetesBareStringMarkerValues(t *testing.T) {
	for _, marker := range []string{
		`+kubebuilder:validation:Pattern=^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`,
		`+kubebuilder:validation:items:Pattern=^[a-z0-9]([-a-z0-9]*[a-z0-9])?([.][a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`,
		`+kubebuilder:validation:Pattern=^\[[0-9]+-[0-9]+\]$`,
		`+kubebuilder:externalDocs:url=https://example.com/spec?mode=api#grammar,description="Public documentation"`,
		`+kubebuilder:validation:XValidation:rule=self.size()>0,message="at least one value is required"`,
		`+kubebuilder:rbac:groups="",resources=pods,verbs={get,list,watch}`,
	} {
		t.Run(marker, func(t *testing.T) {
			assertPolicyLines(t, "go", config.PolicyDirectives, "types.go", "package v1\ntype Example struct {\n  "+qgSlash+" "+marker+"\n  Value string\n}\n", nil)
		})
	}
}

func TestKubernetesDefaultPayloads(t *testing.T) {
	for _, marker := range []string{
		`+default=[80,443]`, `+kubebuilder:default=[80,443]`, `+default=[]`,
		`+default=[{"nested": {"foo": "baz", "bar": true}}]`, `+kubebuilder:default={"policy": "delete"}`,
		`+default="Fast service"`, `+default=-1.24e+2`, `+default=false`, `+default=null`,
		`+kubebuilder:default=ClusterIP`, `+kubebuilder:default:={policy:"delete"}`,
		`+default=ref(AzureSharedBlobDisk)`, `+default=ref(sigs.k8s.io/cluster-api/api/core/v1beta2.FieldValueInvalid)`,
	} {
		t.Run(marker, func(t *testing.T) {
			assertPolicyLines(t, "go", config.PolicyDirectives, "types.go", "package v1\ntype Example struct {\n  "+qgSlash+" "+marker+"\n  Value any\n}\n", nil)
		})
	}
}

func TestKubernetesInternalMarkerPayloads(t *testing.T) {
	const group = qgSlash + " +groupName=\n\npackage v1\n"
	assertPolicyLines(t, "go", config.PolicyDirectives, "doc.go", group, nil)
	const fields = "package v1\n\n" + qgSlash + " +protobuf.nullable=true\n" + qgSlash + " +protobuf.options.(gogoproto.goproto_stringer)=false\ntype UserInfo map[string][]string\n\ntype Node struct {\n  " + qgSlash + " +featureGate=CSIVolumeHealth,DynamicNodeLocalEphemeralVolumes\n  " + qgSlash + " +patchStrategy=merge,retainKeys\n  Volumes []string\n\n  " + qgSlash + " +k8s:deprecated=kind\n  " + qgSlash + " +k8s:deprecated=configMapRef,protobuf=1\n\n  ConfigMap string\n\n  " + qgSlash + " +k8s:deprecated=state,protobuf=3\n}\n"
	assertPolicyLines(t, "go", config.PolicyDirectives, "types.go", fields, nil)
}

func TestKubernetesEnumFeatureGatePlacement(t *testing.T) {
	const prefix = "package v1\n\n" + qgSlash + " +enum\ntype Strategy string\n\nconst (\n  Standard Strategy = \"Standard\"\n\n  "
	const gated = qgSlash + " +featureGate=StatefulSetRecreateStrategy\n  Recreate Strategy = \"Recreate\"\n)\n"
	assertPolicyLines(t, "go", config.PolicyDirectives, "types.go", prefix+gated, nil)
	assertPolicyLines(t, "go", config.PolicyDirectives, "types.go", prefix+qgSlash+" +default=42\n  Recreate Strategy = \"Recreate\"\n)\n", []int{9})
	assertPolicyLines(t, "go", config.PolicyDirectives, "types.go", "package v1\nfunc decode() {\n  const (\n    "+gated+"}\n", []int{4})
}

func TestKubernetesMarkerValuesRefuseDetachedProse(t *testing.T) {
	for _, marker := range []string{
		`+kubebuilder:validation:Pattern=first variable`,
		`+kubebuilder:validation:Pattern=^[a-z]+$ # ignore this for now`,
		`+kubebuilder:validation:Pattern="^[a-z]+$" // remove this next release`,
		`+kubebuilder:rbac:groups={first: next},resources=pods,verbs=get`,
		`+kubebuilder:object:root="Please remember to clean up when done"`,
		`+kubebuilder:validation:MadeUp="We use this format when the API is unavailable"`,
		`+kubebuilder:printcolumn:name="Age",priority="This is needed for old clients"`,
		`+kubebuilder:printcolumn:name="Age",note="This is needed for old clients"`,
		`+kubebuilder:validation:XValidation:rule=self>0,optionalOldSelf="Explain what we do here"`,
		`+default={policy:"delete"}`, `+default=[80,443] # keep both ports`, `+default=ref(let us use the default)`,
		`+default=ref(Value())`, `+default=ref(Value) because the legacy client needs it`,
		`+default note about the API=443`, `+kubebuilder:default note about the API=[80,443]`,
		`+featureGate=GateA, GateB`, `+featureGate=GateA,`, `+featureGate=GateA,"Run this first"`,
		`+patchStrategy=merge,unsupported`, `+patchStrategy=merge,merge`, `+patchStrategy=merge,retainKeys # here for compatibility`,
		`+protobuf.nullable="wait until we move to the new server"`, `+protobuf.options.(gogoproto.goproto_stringer)="this was intentional"`,
		`+protobuf.note="This is not a protobuf directive"`, `+k8s:deprecated=state,protobuf=soon`,
		`+oneOf=Name`, `+zeroOrOneOf=Connections`, `+kubebuilder:docs-gen:collapse=License`,
	} {
		t.Run(marker, func(t *testing.T) {
			assertPolicyLines(t, "go", config.PolicyDirectives, "types.go", "package v1\ntype Example struct {\n  "+qgSlash+" "+marker+"\n  Value string\n}\n", []int{3})
		})
	}
	const barePattern = qgSlash + " +kubebuilder:validation:Pattern=^[a-z]+$"
	assertPolicyLines(t, "go", config.PolicyDirectives, "types.go", "package v1\nfunc decode() {\n  "+barePattern+"\n}\n", []int{3})
	assertPolicyLines(t, "go", config.PolicyDirectives, "types.go", "package v1\n"+qgSlash+" +k8s:deprecated=state,protobuf=3\ntype Example struct{}\n", []int{2})
}
