package controllers

import (
	"context"

	"github.com/kyma-project/compass-manager/api/v1beta1"
	"github.com/pkg/errors"
	log "github.com/sirupsen/logrus"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
)

type ForceReconfigureReconciler struct {
	Client       client.Client
	Log          *log.Logger
	Configurator Configurator
	cluster      *ControlPlaneInterface
}

func NewForceReconfigureReconciler(mgr manager.Manager, log *log.Logger, configurator Configurator, dryRun bool) *ForceReconfigureReconciler {
	return &ForceReconfigureReconciler{
		Client:       mgr.GetClient(),
		Log:          log,
		Configurator: configurator,
		cluster:      NewControlPlaneInterface(mgr.GetClient(), log, dryRun),
	}
}

func (r *ForceReconfigureReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	r.Log.Infof("ForceReconfigure reconciliation triggered for CompassManagerMapping %s", req.Name)

	mapping := v1beta1.CompassManagerMapping{}
	if err := r.Client.Get(ctx, req.NamespacedName, &mapping); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	if mapping.DeletionTimestamp != nil {
		r.Log.Infof("CompassManagerMapping %s is being deleted, skipping", req.Name)
		return ctrl.Result{}, nil
	}

	if mapping.Annotations[AnnotationRefreshCRAToken] != "true" {
		return ctrl.Result{}, nil
	}

	compassRuntimeID := mapping.Labels[LabelCompassID]
	globalAccount := mapping.Labels[LabelGlobalAccountID]

	if compassRuntimeID == "" || globalAccount == "" {
		r.Log.Warnf("CompassManagerMapping %s missing required labels, skipping until labels are set", req.Name)
		return ctrl.Result{}, nil
	}

	kubeconfig, err := r.cluster.GetKubeconfig(req.NamespacedName)
	if err != nil && !isNotFound(err) {
		return ctrl.Result{}, errors.Wrapf(err, "failed to get kubeconfig for CompassManagerMapping %s", req.Name)
	}
	if isNotFound(err) || len(kubeconfig) == 0 {
		r.Log.Warnf("Kubeconfig for CompassManagerMapping %s not available, skipping force reconfiguration", req.Name)
		return ctrl.Result{}, nil
	}

	if err := r.Configurator.ConfigureCompassRuntimeAgent(kubeconfig, compassRuntimeID, globalAccount); err != nil {
		r.Log.Warnf("Failed to reconfigure Compass Runtime Agent for CompassManagerMapping %s: %v", req.Name, err)
		return ctrl.Result{}, errors.Wrapf(err, "failed to reconfigure Compass Runtime Agent for CompassManagerMapping %s", req.Name)
	}

	patch := client.MergeFrom(mapping.DeepCopy())
	delete(mapping.Annotations, AnnotationRefreshCRAToken)
	if err := r.Client.Patch(ctx, &mapping, patch); err != nil {
		return ctrl.Result{}, errors.Wrapf(err, "failed to remove refresh-cra-token annotation from CompassManagerMapping %s", req.Name)
	}

	r.Log.Infof("ForceReconfigure completed for CompassManagerMapping %s", req.Name)
	return ctrl.Result{}, nil
}

func (r *ForceReconfigureReconciler) SetupWithManager(mgr manager.Manager) error {
	annotationFilter := predicate.Funcs{
		CreateFunc: func(e event.CreateEvent) bool {
			return e.Object.GetAnnotations()[AnnotationRefreshCRAToken] == "true"
		},
		UpdateFunc: func(e event.UpdateEvent) bool {
			return e.ObjectNew.GetAnnotations()[AnnotationRefreshCRAToken] == "true"
		},
		DeleteFunc: func(e event.DeleteEvent) bool {
			return false
		},
		GenericFunc: func(e event.GenericEvent) bool {
			return false
		},
	}

	return ctrl.NewControllerManagedBy(mgr).
		For(&v1beta1.CompassManagerMapping{}).
		WithEventFilter(annotationFilter).
		Complete(r)
}
