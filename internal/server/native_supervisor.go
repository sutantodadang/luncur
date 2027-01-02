package server

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/sutantodadang/luncur/internal/native"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

var nativeCRDGVR = schema.GroupVersionResource{Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"}

type nativeCRDSpec struct {
	name        string
	plural      string
	kind        string
	raw         []byte
	needsStatus bool
}

func nativeCRDSpecs() []nativeCRDSpec {
	app, _ := native.CRDJSON()
	rel, _ := native.ReleaseCRDJSON()
	return []nativeCRDSpec{
		{name: "applications.luncur.dev", plural: "applications", kind: "Application", raw: app, needsStatus: true},
		{name: "releases.luncur.dev", plural: "releases", kind: "Release", raw: rel},
	}
}

func (s *server) nativeCRDs() (dynamic.Interface, error) {
	if s.kube == nil {
		return nil, nil
	}
	_, dyn := s.kube.Clients()
	if dyn == nil {
		return nil, fmt.Errorf("dynamic kubernetes client unavailable")
	}
	return dyn, nil
}

func (s *server) nativeCRDReady(ctx context.Context) bool {
	if s.kube == nil {
		return false
	}
	_, dyn := s.kube.Clients()
	if dyn == nil {
		return false
	}
	for _, spec := range nativeCRDSpecs() {
		obj, err := dyn.Resource(nativeCRDGVR).Get(ctx, spec.name, metav1.GetOptions{})
		if err != nil || obj == nil {
			return false
		}
		group, _, _ := unstructured.NestedString(obj.Object, "spec", "group")
		plural, _, _ := unstructured.NestedString(obj.Object, "spec", "names", "plural")
		if group != native.Group || plural != spec.plural {
			return false
		}
	}
	return true
}

func (s *server) nativeRuntimeAvailable(ctx context.Context) bool {
	return s.nativeCRDReady(ctx)
}

// nativeRuntimeState distinguishes absent prerequisites (confirmed legacy)
// from an API failure. Mutation paths must not switch writers on an error.
func (s *server) nativeRuntimeState(ctx context.Context) (bool, error) {
	if s.kube == nil {
		return false, nil
	}
	_, dyn := s.kube.Clients()
	if dyn == nil {
		return false, nil
	}
	for _, spec := range nativeCRDSpecs() {
		obj, err := dyn.Resource(nativeCRDGVR).Get(ctx, spec.name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if obj == nil {
			return false, nil
		}
		group, _, _ := unstructured.NestedString(obj.Object, "spec", "group")
		plural, _, _ := unstructured.NestedString(obj.Object, "spec", "names", "plural")
		if group == "" && plural == "" {
			return false, nil
		}
		if group != native.Group || plural != spec.plural {
			return false, fmt.Errorf("incompatible CRD %s", spec.name)
		}
	}
	return true, nil
}

func validateCRDObject(obj *unstructured.Unstructured, spec nativeCRDSpec) error {
	if obj == nil {
		return fmt.Errorf("crd %s missing", spec.name)
	}
	group, _, _ := unstructured.NestedString(obj.Object, "spec", "group")
	plural, _, _ := unstructured.NestedString(obj.Object, "spec", "names", "plural")
	kind, _, _ := unstructured.NestedString(obj.Object, "spec", "names", "kind")
	scope, _, _ := unstructured.NestedString(obj.Object, "spec", "scope")
	if group != native.Group || plural != spec.plural || kind != spec.kind || scope != "Namespaced" {
		return fmt.Errorf("incompatible CRD %s identity", spec.name)
	}
	versions, _, _ := unstructured.NestedSlice(obj.Object, "spec", "versions")
	found := false
	for _, raw := range versions {
		v, ok := raw.(map[string]any)
		if !ok || v["name"] != native.Version {
			continue
		}
		served, _ := v["served"].(bool)
		storage, _ := v["storage"].(bool)
		if !served || !storage {
			return fmt.Errorf("incompatible CRD %s version serving/storage flags", spec.name)
		}
		props, _, _ := unstructured.NestedMap(v, "schema", "openAPIV3Schema", "properties", "spec", "properties")
		if len(props) == 0 {
			return fmt.Errorf("incompatible CRD %s spec schema", spec.name)
		}
		required := []string{"image"}
		if spec.kind == "Application" {
			required = append(required, "kind", "deployStamp", "securityProfile")
		} else {
			required = append(required, "artifacts")
		}
		for _, field := range required {
			if _, ok := props[field]; !ok {
				return fmt.Errorf("incompatible CRD %s schema missing %s", spec.name, field)
			}
		}
		if spec.needsStatus {
			if _, ok := v["subresources"].(map[string]any)["status"]; !ok {
				return fmt.Errorf("incompatible CRD %s missing status subresource", spec.name)
			}
		}
		found = true
		break
	}
	if !found {
		return fmt.Errorf("incompatible CRD %s missing %s version", spec.name, native.Version)
	}
	return nil
}

func crdEstablished(obj *unstructured.Unstructured) bool {
	items, _, _ := unstructured.NestedSlice(obj.Object, "status", "conditions")
	for _, raw := range items {
		c, ok := raw.(map[string]any)
		if ok && c["type"] == "Established" && c["status"] == "True" {
			return true
		}
	}
	return false
}

func (s *server) waitCRDEstablished(ctx context.Context, dyn dynamic.Interface, name string) error {
	r := dyn.Resource(nativeCRDGVR)
	for {
		obj, err := r.Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if obj != nil && crdEstablished(obj) {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("crd %s was not Established: %w", name, ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func (s *server) ensureCRD(ctx context.Context, spec nativeCRDSpec) error {
	dyn, err := s.nativeCRDs()
	if err != nil || dyn == nil {
		return err
	}
	r := dyn.Resource(nativeCRDGVR)
	existing, err := r.Get(ctx, spec.name, metav1.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	if existing != nil && err == nil {
		if err := validateCRDObject(existing, spec); err != nil {
			return err
		}
		return s.waitCRDEstablished(ctx, dyn, spec.name)
	}
	var raw map[string]any
	if err := jsonUnmarshal(spec.raw, &raw); err != nil {
		return err
	}
	desired := &unstructured.Unstructured{Object: raw}
	if _, err := r.Create(ctx, desired, metav1.CreateOptions{FieldManager: "luncur"}); err != nil {
		if !apierrors.IsAlreadyExists(err) {
			return fmt.Errorf("create CRD %s: %w", spec.name, err)
		}
		existing, getErr := r.Get(ctx, spec.name, metav1.GetOptions{})
		if getErr != nil {
			return getErr
		}
		if err := validateCRDObject(existing, spec); err != nil {
			return err
		}
	}
	return s.waitCRDEstablished(ctx, dyn, spec.name)
}

func jsonUnmarshal(raw []byte, v any) error {
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("decode embedded CRD: %w", err)
	}
	return nil
}

// ensureNativeCRD installs and validates both Application and Release CRDs.
func (s *server) ensureNativeCRD(ctx context.Context) error {
	if s.kube == nil {
		return nil
	}
	if _, err := s.nativeCRDs(); err != nil {
		return err
	}
	for _, spec := range nativeCRDSpecs() {
		if err := s.ensureCRD(ctx, spec); err != nil {
			return err
		}
	}
	return nil
}

// Supervisors are per namespace. A standalone operator owns a namespace when
// its Deployment args already target that namespace; embedded controllers must
// leave those namespaces alone.
func (s *server) standaloneOwnedNamespace(ctx context.Context, namespace string) bool {
	cs, _ := s.kube.Clients()
	if cs == nil {
		return false
	}
	continueToken := ""
	for page := 0; page < 100; page++ {
		opts := metav1.ListOptions{Limit: 100}
		if page > 0 {
			opts.Continue = continueToken
		}
		deps, err := cs.AppsV1().Deployments("luncur-native-system").List(ctx, opts)
		if err != nil {
			log.Printf("native supervisor: list standalone operators: %v", err)
			return false
		}
		for _, dep := range deps.Items {
			for _, c := range dep.Spec.Template.Spec.Containers {
				for i, arg := range c.Args {
					if arg == "--namespace="+namespace {
						return true
					}
					if arg == "--namespace" && i+1 < len(c.Args) && c.Args[i+1] == namespace {
						return true
					}
				}
			}
		}
		continueToken = deps.GetContinue()
		if continueToken == "" {
			return false
		}
	}
	log.Printf("native supervisor: standalone operator inventory exceeded bounded pages")
	return true
}

type nativeSupervisorState struct {
	done   chan struct{}
	synced bool
}

var newNativeController = native.New

func supervisorBackoff(attempt int) time.Duration {
	if attempt < 0 {
		attempt = 0
	}
	if attempt > 5 {
		attempt = 5
	}
	base := time.Second * time.Duration(1<<attempt)
	if base > 30*time.Second {
		base = 30 * time.Second
	}
	var b [2]byte
	_, _ = rand.Read(b[:])
	jitter := time.Duration(binary.LittleEndian.Uint16(b[:])) % (time.Second / 2)
	if base == 30*time.Second {
		return base
	}
	return base + jitter
}

// superviseNative keeps exactly one embedded controller running for one
// namespace. Concurrent callers wait for the existing supervisor; transient
// controller failures retry with a fresh controller and bounded backoff.
func (s *server) superviseNative(ctx context.Context, namespace string) error {
	if s.kube == nil {
		return nil
	}
	if s.standaloneOwnedNamespace(ctx, namespace) {
		return nil
	}
	s.nativeMu.Lock()
	if s.nativeSupervisors == nil {
		s.nativeSupervisors = map[string]*nativeSupervisorState{}
	}
	if existing, ok := s.nativeSupervisors[namespace]; ok {
		s.nativeMu.Unlock()
		select {
		case <-ctx.Done():
		case <-existing.done:
		}
		return nil
	}
	state := &nativeSupervisorState{done: make(chan struct{})}
	s.nativeSupervisors[namespace] = state
	s.nativeMu.Unlock()
	defer func() {
		s.nativeMu.Lock()
		if s.nativeSupervisors[namespace] == state {
			delete(s.nativeSupervisors, namespace)
		}
		state.synced = false
		s.nativeMu.Unlock()
		close(state.done)
	}()
	enabled, err := s.nativeRuntimeState(ctx)
	if err != nil {
		return err
	}
	if !enabled {
		return fmt.Errorf("native CRDs are not ready")
	}
	_, dyn := s.kube.Clients()
	if dyn == nil {
		return fmt.Errorf("dynamic kubernetes client unavailable")
	}
	attempt := 0
	for {
		if ctx.Err() != nil {
			return nil
		}
		c, err := newNativeController(dyn, namespace, false, 2)
		if err != nil {
			return err
		}
		s.nativeMu.Lock()
		state.synced = false
		s.nativeMu.Unlock()
		err = c.RunWithReady(ctx, func() {
			s.nativeMu.Lock()
			state.synced = true
			s.nativeMu.Unlock()
		})
		s.nativeMu.Lock()
		state.synced = false
		s.nativeMu.Unlock()
		if ctx.Err() != nil {
			return nil
		}
		if err == nil {
			return fmt.Errorf("native controller %s exited without cancellation", namespace)
		}
		log.Printf("native controller %s: %v (retrying)", namespace, err)
		timer := time.NewTimer(supervisorBackoff(attempt))
		attempt++
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
	}
}
