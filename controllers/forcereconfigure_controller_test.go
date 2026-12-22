package controllers

import (
	"context"
	"errors"
	"testing"

	"github.com/kyma-project/compass-manager/api/v1beta1"
	"github.com/kyma-project/compass-manager/controllers/mocks"
	"github.com/sirupsen/logrus"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func newForceReconfigureTestScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	s := runtime.NewScheme()
	if err := corev1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	if err := v1beta1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	return s
}

func newTestReconciler(fakeClient *fake.ClientBuilder, mockConfigurator *mocks.Configurator) *ForceReconfigureReconciler {
	s := fakeClient.Build()
	logger := logrus.New()
	return &ForceReconfigureReconciler{
		Client:       s,
		Log:          logger,
		Configurator: mockConfigurator,
		cluster:      NewControlPlaneInterface(s, logger, false),
	}
}

func testMapping(name types.NamespacedName, annotations map[string]string) *v1beta1.CompassManagerMapping {
	return &v1beta1.CompassManagerMapping{
		ObjectMeta: metav1.ObjectMeta{
			Name:        name.Name,
			Namespace:   name.Namespace,
			Annotations: annotations,
			Labels: map[string]string{
				LabelCompassID:       "runtime-id",
				LabelGlobalAccountID: "global-account",
				LabelKymaName:        name.Name,
			},
		},
	}
}

func testSecret(name types.NamespacedName, kubeconfig []byte) *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name.Name,
			Namespace: name.Namespace,
			Labels:    map[string]string{LabelKymaName: name.Name},
		},
		Data: map[string][]byte{KubeconfigKey: kubeconfig},
	}
}

func TestForceReconfigure_SkipsWhenLabelsMissing(t *testing.T) {
	t.Parallel()

	name := types.NamespacedName{Name: "test-mapping", Namespace: "kcp-system"}
	mapping := &v1beta1.CompassManagerMapping{
		ObjectMeta: metav1.ObjectMeta{
			Name:        name.Name,
			Namespace:   name.Namespace,
			Annotations: map[string]string{AnnotationRefreshCRAToken: "true"},
		},
	}

	mockConfigurator := &mocks.Configurator{}
	s := newForceReconfigureTestScheme(t)
	reconciler := newTestReconciler(fake.NewClientBuilder().WithScheme(s).WithObjects(mapping), mockConfigurator)

	_, err := reconciler.Reconcile(context.Background(), ctrl.Request{NamespacedName: name})
	if err != nil {
		t.Fatalf("expected no error on missing labels, got: %v", err)
	}
	mockConfigurator.AssertNotCalled(t, "ConfigureCompassRuntimeAgent")
}

func TestForceReconfigure_SkipsWhenAnnotationAbsent(t *testing.T) {
	t.Parallel()

	name := types.NamespacedName{Name: "test-mapping", Namespace: "kcp-system"}
	mapping := testMapping(name, nil)

	mockConfigurator := &mocks.Configurator{}
	s := newForceReconfigureTestScheme(t)
	reconciler := newTestReconciler(fake.NewClientBuilder().WithScheme(s).WithObjects(mapping), mockConfigurator)

	_, err := reconciler.Reconcile(context.Background(), ctrl.Request{NamespacedName: name})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	mockConfigurator.AssertNotCalled(t, "ConfigureCompassRuntimeAgent")
}

func TestForceReconfigure_SkipsWhenDeletionInProgress(t *testing.T) {
	t.Parallel()

	name := types.NamespacedName{Name: "test-mapping", Namespace: "kcp-system"}
	now := metav1.Now()
	mapping := testMapping(name, map[string]string{AnnotationRefreshCRAToken: "true"})
	mapping.DeletionTimestamp = &now
	mapping.Finalizers = []string{Finalizer}

	mockConfigurator := &mocks.Configurator{}
	s := newForceReconfigureTestScheme(t)
	reconciler := newTestReconciler(fake.NewClientBuilder().WithScheme(s).WithObjects(mapping), mockConfigurator)

	_, err := reconciler.Reconcile(context.Background(), ctrl.Request{NamespacedName: name})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	mockConfigurator.AssertNotCalled(t, "ConfigureCompassRuntimeAgent")
}

func TestForceReconfigure_StopsWhenKubeconfigMissing(t *testing.T) {
	t.Parallel()

	name := types.NamespacedName{Name: "test-mapping", Namespace: "kcp-system"}
	mapping := testMapping(name, map[string]string{AnnotationRefreshCRAToken: "true"})

	mockConfigurator := &mocks.Configurator{}
	s := newForceReconfigureTestScheme(t)
	reconciler := newTestReconciler(fake.NewClientBuilder().WithScheme(s).WithObjects(mapping), mockConfigurator)

	result, err := reconciler.Reconcile(context.Background(), ctrl.Request{NamespacedName: name})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if result.RequeueAfter != 0 {
		t.Fatalf("expected no requeue, got RequeueAfter=%s", result.RequeueAfter)
	}
	mockConfigurator.AssertNotCalled(t, "ConfigureCompassRuntimeAgent")
}

func TestForceReconfigure_ConfiguresAndRemovesAnnotation(t *testing.T) {
	t.Parallel()

	name := types.NamespacedName{Name: "test-mapping", Namespace: "kcp-system"}
	kubeconfig := []byte("kubeconfig-data")
	mapping := testMapping(name, map[string]string{AnnotationRefreshCRAToken: "true"})
	secret := testSecret(name, kubeconfig)

	mockConfigurator := &mocks.Configurator{}
	mockConfigurator.On("ConfigureCompassRuntimeAgent", kubeconfig, "runtime-id", "global-account").Return(nil)

	s := newForceReconfigureTestScheme(t)
	reconciler := newTestReconciler(fake.NewClientBuilder().WithScheme(s).WithObjects(mapping, secret), mockConfigurator)

	_, err := reconciler.Reconcile(context.Background(), ctrl.Request{NamespacedName: name})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	mockConfigurator.AssertCalled(t, "ConfigureCompassRuntimeAgent", kubeconfig, "runtime-id", "global-account")

	updated := &v1beta1.CompassManagerMapping{}
	if err := reconciler.Client.Get(context.Background(), name, updated); err != nil {
		t.Fatalf("failed to get updated mapping: %v", err)
	}
	if updated.Annotations[AnnotationRefreshCRAToken] != "" {
		t.Fatal("expected force-reconfigure annotation to be removed after successful reconfiguration")
	}
}

func TestForceReconfigure_KeepsAnnotationOnConfigureFailure(t *testing.T) {
	t.Parallel()

	name := types.NamespacedName{Name: "test-mapping", Namespace: "kcp-system"}
	kubeconfig := []byte("kubeconfig-data")
	mapping := testMapping(name, map[string]string{AnnotationRefreshCRAToken: "true"})
	secret := testSecret(name, kubeconfig)

	mockConfigurator := &mocks.Configurator{}
	mockConfigurator.On("ConfigureCompassRuntimeAgent", kubeconfig, "runtime-id", "global-account").Return(errors.New("configuration failed"))

	s := newForceReconfigureTestScheme(t)
	reconciler := newTestReconciler(fake.NewClientBuilder().WithScheme(s).WithObjects(mapping, secret), mockConfigurator)

	_, err := reconciler.Reconcile(context.Background(), ctrl.Request{NamespacedName: name})
	if err == nil {
		t.Fatal("expected error on configuration failure")
	}

	updated := &v1beta1.CompassManagerMapping{}
	if err := reconciler.Client.Get(context.Background(), name, updated); err != nil {
		t.Fatalf("failed to get mapping: %v", err)
	}
	if updated.Annotations[AnnotationRefreshCRAToken] == "" {
		t.Fatal("expected force-reconfigure annotation to be retained after failed reconfiguration")
	}
}
