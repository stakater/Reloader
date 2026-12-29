package strimzipodset

import (
	"encoding/json"
	"testing"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/serializer"
)

func TestPodSetRoundTripDropsPodTemplate(t *testing.T) {
	raw := []byte(`{
		"apiVersion": "core.strimzi.io/v1beta2",
		"kind": "StrimziPodSet",
		"metadata": {"name": "my-cluster-kafka", "namespace": "streams"},
		"spec": {
			"selector": {"matchLabels": {"strimzi.io/cluster": "my-cluster"}},
			"pods": [{
				"metadata": {"name": "my-cluster-kafka-0"},
				"spec": {"containers": [{"name": "kafka", "env": [
					{"name": "CERT", "valueFrom": {"secretKeyRef": {"name": "cluster-ca", "key": "ca.crt"}}}
				]}]}
			}]
		}
	}`)

	scheme := runtime.NewScheme()
	if err := AddToScheme(scheme); err != nil {
		t.Fatalf("scheme: %v", err)
	}
	decode := serializer.NewCodecFactory(scheme).UniversalDeserializer()
	obj, _, err := decode.Decode(raw, nil, nil)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	podSet := obj.(*PodSet)
	ref := podSet.Spec.Pods[0].Spec.Containers[0].Env[0].ValueFrom.SecretKeyRef
	if ref == nil || ref.Name != "cluster-ca" {
		t.Fatalf("secret ref = %+v", ref)
	}

	out, err := json.Marshal(podSet)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var sent map[string]any
	if err := json.Unmarshal(out, &sent); err != nil {
		t.Fatalf("remarshal: %v", err)
	}
	spec, _ := sent["spec"].(map[string]any)
	if _, ok := spec["pods"]; ok {
		t.Fatalf("marshalled spec still carries pods: %s", out)
	}
}
