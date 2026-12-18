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

func TestForceReconfigure_SkipsWhenAnnotationAbsent(t *testing.T) {
	t.Parallel()

	name := types.NamespacedName{Name: "test-mapping", Namespace: "kcp-system"}
	mapping := &v1beta1.CompassManagerMapping{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name.Name,
			Namespace: name.Namespace,
			Labels: map[string]string{
				LabelCompassID:       "runtime-id",
				LabelGlobalAccountID: "global-account",
				LabelKymaName:        name.Name,
			},
		},
	}

	mockConfigurator := &mocks.Configurator{}
	fakeClient := fake.NewClientBuilder().WithScheme(newForceReconfigureTestScheme(t)).WithObjects(mapping).Build()
	logger := logrus.New()

	reconciler := &ForceReconfigureReconciler{
		Client:       fakeClient,
		Log:          logger,
		Configurator: mockConfigurator,
		cluster:      NewControlPlaneInterface(fakeClient, logger, false),
	}

	_, err := reconciler.Reconcile(context.Background(), ctrl.Request{NamespacedName: name})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	mockConfigurator.AssertNotCalled(t, "ConfigureCompassRuntimeAgent")
}

func TestForceReconfigure_ConfiguresAndRemovesAnnotation(t *testing.T) {
	t.Parallel()

	name := types.NamespacedName{Name: "test-mapping", Namespace: "kcp-system"}
	kubeconfig := []byte("kubeconfig-data")
	mapping := &v1beta1.CompassManagerMapping{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name.Name,
			Namespace: name.Namespace,
			Annotations: map[string]string{
				AnnotationForceReconfigure: "true",
			},
			Labels: map[string]string{
				LabelCompassID:       "runtime-id",
				LabelGlobalAccountID: "global-account",
				LabelKymaName:        name.Name,
			},
		},
	}
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name.Name,
			Namespace: name.Namespace,
			Labels:    map[string]string{LabelKymaName: name.Name},
		},
		Data: map[string][]byte{KubeconfigKey: kubeconfig},
	}

	mockConfigurator := &mocks.Configurator{}
	mockConfigurator.On("ConfigureCompassRuntimeAgent", kubeconfig, "runtime-id", "global-account").Return(nil)

	s := newForceReconfigureTestScheme(t)
	fakeClient := fake.NewClientBuilder().WithScheme(s).WithObjects(mapping, secret).Build()
	logger := logrus.New()

	reconciler := &ForceReconfigureReconciler{
		Client:       fakeClient,
		Log:          logger,
		Configurator: mockConfigurator,
		cluster:      NewControlPlaneInterface(fakeClient, logger, false),
	}

	_, err := reconciler.Reconcile(context.Background(), ctrl.Request{NamespacedName: name})
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	mockConfigurator.AssertCalled(t, "ConfigureCompassRuntimeAgent", kubeconfig, "runtime-id", "global-account")

	updated := &v1beta1.CompassManagerMapping{}
	if err := fakeClient.Get(context.Background(), name, updated); err != nil {
		t.Fatalf("failed to get updated mapping: %v", err)
	}
	if updated.Annotations[AnnotationForceReconfigure] != "" {
		t.Fatal("expected force-reconfigure annotation to be removed after successful reconfiguration")
	}
}

func TestForceReconfigure_KeepsAnnotationOnConfigureFailure(t *testing.T) {
	t.Parallel()

	name := types.NamespacedName{Name: "test-mapping", Namespace: "kcp-system"}
	kubeconfig := []byte("kubeconfig-data")
	mapping := &v1beta1.CompassManagerMapping{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name.Name,
			Namespace: name.Namespace,
			Annotations: map[string]string{
				AnnotationForceReconfigure: "true",
			},
			Labels: map[string]string{
				LabelCompassID:       "runtime-id",
				LabelGlobalAccountID: "global-account",
				LabelKymaName:        name.Name,
			},
		},
	}
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name.Name,
			Namespace: name.Namespace,
			Labels:    map[string]string{LabelKymaName: name.Name},
		},
		Data: map[string][]byte{KubeconfigKey: kubeconfig},
	}

	mockConfigurator := &mocks.Configurator{}
	mockConfigurator.On("ConfigureCompassRuntimeAgent", kubeconfig, "runtime-id", "global-account").Return(errors.New("configuration failed"))

	s := newForceReconfigureTestScheme(t)
	fakeClient := fake.NewClientBuilder().WithScheme(s).WithObjects(mapping, secret).Build()
	logger := logrus.New()

	reconciler := &ForceReconfigureReconciler{
		Client:       fakeClient,
		Log:          logger,
		Configurator: mockConfigurator,
		cluster:      NewControlPlaneInterface(fakeClient, logger, false),
	}

	_, err := reconciler.Reconcile(context.Background(), ctrl.Request{NamespacedName: name})
	if err == nil {
		t.Fatal("expected error on configuration failure")
	}

	updated := &v1beta1.CompassManagerMapping{}
	if err := fakeClient.Get(context.Background(), name, updated); err != nil {
		t.Fatalf("failed to get mapping: %v", err)
	}
	if updated.Annotations[AnnotationForceReconfigure] == "" {
		t.Fatal("expected force-reconfigure annotation to be retained after failed reconfiguration")
	}
}
