package controller

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	appsv1 "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	testclient "k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"
	"k8s.io/client-go/tools/cache"
	"k8s.io/client-go/util/workqueue"

	"github.com/stakater/Reloader/internal/pkg/handler"
	"github.com/stakater/Reloader/internal/pkg/metrics"
	"github.com/stakater/Reloader/internal/pkg/options"
	"github.com/stakater/Reloader/pkg/common"
)

// mockResourceHandler implements handler.ResourceHandler and handler.TimedHandler for testing.
type mockResourceHandler struct {
	handleErr   error
	handleCalls int
	enqueueTime time.Time
}

func (m *mockResourceHandler) Handle() error {
	m.handleCalls++
	return m.handleErr
}

func (m *mockResourceHandler) GetConfig() (common.Config, string) {
	return common.Config{
		ResourceName: "test-resource",
		Namespace:    "test-ns",
		Type:         "configmap",
		SHAValue:     "sha256:test",
	}, "test-resource"
}

func (m *mockResourceHandler) GetEnqueueTime() time.Time {
	return m.enqueueTime
}

// resetGlobalState resets global variables between tests
func resetGlobalState() {
	secretControllerInitialized.Store(false)
	configmapControllerInitialized.Store(false)
	storeSelectedNamespaces([]string{})
}

// newTestController creates a controller for testing without starting informers
func newTestController(ignoredNamespaces []string, namespaceSelector string) *Controller {
	queue := workqueue.NewTypedRateLimitingQueue(workqueue.DefaultTypedControllerRateLimiter[any]())
	collectors := metrics.NewCollectors()

	return &Controller{
		queue:             queue,
		ignoredNamespaces: ignoredNamespaces,
		namespaceSelector: namespaceSelector,
		collectors:        collectors,
		resource:          "configmaps",
	}
}

func TestResourceInIgnoredNamespace(t *testing.T) {
	tests := []struct {
		name              string
		ignoredNamespaces []string
		resource          interface{}
		expected          bool
	}{
		{
			name:              "ConfigMap in ignored namespace",
			ignoredNamespaces: []string{"kube-system", "default"},
			resource: &v1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-cm",
					Namespace: "kube-system",
				},
			},
			expected: true,
		},
		{
			name:              "ConfigMap not in ignored namespace",
			ignoredNamespaces: []string{"kube-system", "default"},
			resource: &v1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-cm",
					Namespace: "my-namespace",
				},
			},
			expected: false,
		},
		{
			name:              "Secret in ignored namespace",
			ignoredNamespaces: []string{"kube-system"},
			resource: &v1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-secret",
					Namespace: "kube-system",
				},
			},
			expected: true,
		},
		{
			name:              "Secret not in ignored namespace",
			ignoredNamespaces: []string{"kube-system"},
			resource: &v1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-secret",
					Namespace: "my-namespace",
				},
			},
			expected: false,
		},
		{
			name:              "Empty ignored namespaces list",
			ignoredNamespaces: []string{},
			resource: &v1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-cm",
					Namespace: "any-namespace",
				},
			},
			expected: false,
		},
		{
			name:              "Unknown resource type",
			ignoredNamespaces: []string{"kube-system"},
			resource:          &v1.Pod{}, // Not a ConfigMap or Secret
			expected:          false,
		},
	}

	for _, tt := range tests {
		t.Run(
			tt.name, func(t *testing.T) {
				c := newTestController(tt.ignoredNamespaces, "")
				result := c.resourceInIgnoredNamespace(tt.resource)
				assert.Equal(t, tt.expected, result)
			},
		)
	}
}

func TestResourceInSelectedNamespaces(t *testing.T) {
	tests := []struct {
		name              string
		namespaceSelector string
		cachedNamespaces  []string
		resource          interface{}
		expected          bool
	}{
		{
			name:              "No namespace selector - all namespaces allowed",
			namespaceSelector: "",
			cachedNamespaces:  []string{},
			resource: &v1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-cm",
					Namespace: "any-namespace",
				},
			},
			expected: true,
		},
		{
			name:              "ConfigMap in selected namespace",
			namespaceSelector: "env=prod",
			cachedNamespaces:  []string{"prod-ns", "staging-ns"},
			resource: &v1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-cm",
					Namespace: "prod-ns",
				},
			},
			expected: true,
		},
		{
			name:              "ConfigMap not in selected namespace",
			namespaceSelector: "env=prod",
			cachedNamespaces:  []string{"prod-ns"},
			resource: &v1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-cm",
					Namespace: "dev-ns",
				},
			},
			expected: false,
		},
		{
			name:              "Secret in selected namespace",
			namespaceSelector: "env=prod",
			cachedNamespaces:  []string{"prod-ns"},
			resource: &v1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-secret",
					Namespace: "prod-ns",
				},
			},
			expected: true,
		},
		{
			name:              "Secret not in selected namespace",
			namespaceSelector: "env=prod",
			cachedNamespaces:  []string{"prod-ns"},
			resource: &v1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-secret",
					Namespace: "dev-ns",
				},
			},
			expected: false,
		},
		{
			name:              "Unknown resource type with selector",
			namespaceSelector: "env=prod",
			cachedNamespaces:  []string{"prod-ns"},
			resource:          &v1.Pod{},
			expected:          false,
		},
	}

	for _, tt := range tests {
		t.Run(
			tt.name, func(t *testing.T) {
				resetGlobalState()
				storeSelectedNamespaces(tt.cachedNamespaces)

				c := newTestController([]string{}, tt.namespaceSelector)
				result := c.resourceInSelectedNamespaces(tt.resource)
				assert.Equal(t, tt.expected, result)
			},
		)
	}
}

func TestAddSelectedNamespaceToCache(t *testing.T) {
	resetGlobalState()

	c := newTestController([]string{}, "env=prod")

	// Add first namespace
	ns1 := v1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: "namespace-1"},
	}
	c.addSelectedNamespaceToCache(ns1)
	assert.Contains(t, loadSelectedNamespaces(), "namespace-1")
	assert.Len(t, loadSelectedNamespaces(), 1)

	// Add second namespace
	ns2 := v1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: "namespace-2"},
	}
	c.addSelectedNamespaceToCache(ns2)
	assert.Contains(t, loadSelectedNamespaces(), "namespace-1")
	assert.Contains(t, loadSelectedNamespaces(), "namespace-2")
	assert.Len(t, loadSelectedNamespaces(), 2)
}

func TestRemoveSelectedNamespaceFromCache(t *testing.T) {
	tests := []struct {
		name              string
		initialCache      []string
		namespaceToRemove string
		expectedCache     []string
	}{
		{
			name:              "Remove existing namespace",
			initialCache:      []string{"ns-1", "ns-2", "ns-3"},
			namespaceToRemove: "ns-2",
			expectedCache:     []string{"ns-1", "ns-3"},
		},
		{
			name:              "Remove non-existing namespace",
			initialCache:      []string{"ns-1", "ns-2"},
			namespaceToRemove: "ns-3",
			expectedCache:     []string{"ns-1", "ns-2"},
		},
		{
			name:              "Remove from empty cache",
			initialCache:      []string{},
			namespaceToRemove: "ns-1",
			expectedCache:     []string{},
		},
		{
			name:              "Remove only namespace",
			initialCache:      []string{"ns-1"},
			namespaceToRemove: "ns-1",
			expectedCache:     []string{},
		},
	}

	for _, tt := range tests {
		t.Run(
			tt.name, func(t *testing.T) {
				resetGlobalState()
				storeSelectedNamespaces(tt.initialCache)

				c := newTestController([]string{}, "env=prod")
				ns := v1.Namespace{
					ObjectMeta: metav1.ObjectMeta{Name: tt.namespaceToRemove},
				}
				c.removeSelectedNamespaceFromCache(ns)

				assert.ElementsMatch(t, tt.expectedCache, loadSelectedNamespacesList())
			},
		)
	}
}

func TestAddHandler(t *testing.T) {
	tests := []struct {
		name              string
		reloadOnCreate    string
		syncAfterRestart  bool
		ignoredNamespaces []string
		resource          interface{}
		controllersInit   bool
		isInInitialList   bool
		expectQueueItem   bool
	}{
		{
			// With --namespaces, every namespace has its own controller, but the initialized
			// flags are shared: a controller that syncs after another one already set them
			// still receives its existing resources as adds from the initial list.
			name:              "Initial list after another controller initialized - should not queue",
			reloadOnCreate:    "true",
			ignoredNamespaces: []string{},
			resource: &v1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-cm",
					Namespace: "default",
				},
			},
			controllersInit: true,
			isInInitialList: true,
			expectQueueItem: false,
		},
		{
			name:              "Initial list with SyncAfterRestart - should queue",
			reloadOnCreate:    "true",
			syncAfterRestart:  true,
			ignoredNamespaces: []string{},
			resource: &v1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-cm",
					Namespace: "default",
				},
			},
			controllersInit: true,
			isInInitialList: true,
			expectQueueItem: true,
		},
		{
			name:              "Namespace resource - should not queue",
			reloadOnCreate:    "true",
			ignoredNamespaces: []string{},
			resource: &v1.Namespace{
				ObjectMeta: metav1.ObjectMeta{Name: "test-ns"},
			},
			controllersInit: true,
			expectQueueItem: false,
		},
		{
			name:              "ReloadOnCreate disabled",
			reloadOnCreate:    "false",
			ignoredNamespaces: []string{},
			resource: &v1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-cm",
					Namespace: "default",
				},
			},
			controllersInit: true,
			expectQueueItem: false,
		},
		{
			name:              "ConfigMap in ignored namespace",
			reloadOnCreate:    "true",
			ignoredNamespaces: []string{"kube-system"},
			resource: &v1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-cm",
					Namespace: "kube-system",
				},
			},
			controllersInit: true,
			expectQueueItem: false,
		},
		{
			name:              "Controllers not initialized",
			reloadOnCreate:    "true",
			ignoredNamespaces: []string{},
			resource: &v1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-cm",
					Namespace: "default",
				},
			},
			controllersInit: false,
			expectQueueItem: false,
		},
		{
			name:              "Valid ConfigMap - should queue",
			reloadOnCreate:    "true",
			ignoredNamespaces: []string{},
			resource: &v1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-cm",
					Namespace: "default",
				},
			},
			controllersInit: true,
			expectQueueItem: true,
		},
	}

	originalSync := options.SyncAfterRestart
	defer func() { options.SyncAfterRestart = originalSync }()

	for _, tt := range tests {
		t.Run(
			tt.name, func(t *testing.T) {
				resetGlobalState()
				options.ReloadOnCreate = tt.reloadOnCreate
				options.SyncAfterRestart = tt.syncAfterRestart
				secretControllerInitialized.Store(tt.controllersInit)
				configmapControllerInitialized.Store(tt.controllersInit)

				c := newTestController(tt.ignoredNamespaces, "")
				c.Add(tt.resource, tt.isInInitialList)

				if tt.expectQueueItem {
					assert.Equal(t, 1, c.queue.Len(), "Expected queue to have 1 item")
				} else {
					assert.Equal(t, 0, c.queue.Len(), "Expected queue to be empty")
				}
			},
		)
	}
}

func TestUpdateHandler(t *testing.T) {
	tests := []struct {
		name              string
		ignoredNamespaces []string
		namespaceSelector string
		cachedNamespaces  []string
		oldResource       interface{}
		newResource       interface{}
		expectQueueItem   bool
	}{
		{
			name:              "Namespace resource - should not queue",
			ignoredNamespaces: []string{},
			oldResource: &v1.Namespace{
				ObjectMeta: metav1.ObjectMeta{Name: "test-ns"},
			},
			newResource: &v1.Namespace{
				ObjectMeta: metav1.ObjectMeta{Name: "test-ns"},
			},
			expectQueueItem: false,
		},
		{
			name:              "ConfigMap in ignored namespace",
			ignoredNamespaces: []string{"kube-system"},
			oldResource: &v1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-cm",
					Namespace: "kube-system",
				},
			},
			newResource: &v1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-cm",
					Namespace: "kube-system",
				},
			},
			expectQueueItem: false,
		},
		{
			name:              "ConfigMap not in selected namespace",
			ignoredNamespaces: []string{},
			namespaceSelector: "env=prod",
			cachedNamespaces:  []string{"prod-ns"},
			oldResource: &v1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-cm",
					Namespace: "dev-ns",
				},
			},
			newResource: &v1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-cm",
					Namespace: "dev-ns",
				},
			},
			expectQueueItem: false,
		},
		{
			name:              "Valid ConfigMap update - should queue",
			ignoredNamespaces: []string{},
			oldResource: &v1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-cm",
					Namespace: "default",
				},
				Data: map[string]string{"key": "old-value"},
			},
			newResource: &v1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-cm",
					Namespace: "default",
				},
				Data: map[string]string{"key": "new-value"},
			},
			expectQueueItem: true,
		},
		{
			name:              "Valid Secret update - should queue",
			ignoredNamespaces: []string{},
			oldResource: &v1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-secret",
					Namespace: "default",
				},
			},
			newResource: &v1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-secret",
					Namespace: "default",
				},
			},
			expectQueueItem: true,
		},
	}

	for _, tt := range tests {
		t.Run(
			tt.name, func(t *testing.T) {
				resetGlobalState()
				if tt.cachedNamespaces != nil {
					storeSelectedNamespaces(tt.cachedNamespaces)
				}

				c := newTestController(tt.ignoredNamespaces, tt.namespaceSelector)
				c.Update(tt.oldResource, tt.newResource)

				if tt.expectQueueItem {
					assert.Equal(t, 1, c.queue.Len(), "Expected queue to have 1 item")
					// Verify the queued item is the correct type
					item, _ := c.queue.Get()
					_, ok := item.(handler.ResourceUpdatedHandler)
					assert.True(t, ok, "Expected ResourceUpdatedHandler in queue")
					c.queue.Done(item)
				} else {
					assert.Equal(t, 0, c.queue.Len(), "Expected queue to be empty")
				}
			},
		)
	}
}

func TestDeleteHandler(t *testing.T) {
	tests := []struct {
		name              string
		reloadOnDelete    string
		ignoredNamespaces []string
		resource          interface{}
		controllersInit   bool
		expectQueueItem   bool
	}{
		{
			name:              "ReloadOnDelete disabled",
			reloadOnDelete:    "false",
			ignoredNamespaces: []string{},
			resource: &v1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-cm",
					Namespace: "default",
				},
			},
			controllersInit: true,
			expectQueueItem: false,
		},
		{
			name:              "ConfigMap in ignored namespace",
			reloadOnDelete:    "true",
			ignoredNamespaces: []string{"kube-system"},
			resource: &v1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-cm",
					Namespace: "kube-system",
				},
			},
			controllersInit: true,
			expectQueueItem: false,
		},
		{
			name:              "Controllers not initialized",
			reloadOnDelete:    "true",
			ignoredNamespaces: []string{},
			resource: &v1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-cm",
					Namespace: "default",
				},
			},
			controllersInit: false,
			expectQueueItem: false,
		},
		{
			name:              "Valid ConfigMap delete - should queue",
			reloadOnDelete:    "true",
			ignoredNamespaces: []string{},
			resource: &v1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-cm",
					Namespace: "default",
				},
			},
			controllersInit: true,
			expectQueueItem: true,
		},
		{
			name:              "Namespace delete - updates cache",
			reloadOnDelete:    "false", // Disable to test cache update only
			ignoredNamespaces: []string{},
			resource: &v1.Namespace{
				ObjectMeta: metav1.ObjectMeta{Name: "test-ns"},
			},
			controllersInit: true,
			expectQueueItem: false,
		},
	}

	for _, tt := range tests {
		t.Run(
			tt.name, func(t *testing.T) {
				resetGlobalState()
				options.ReloadOnDelete = tt.reloadOnDelete
				secretControllerInitialized.Store(tt.controllersInit)
				configmapControllerInitialized.Store(tt.controllersInit)

				c := newTestController(tt.ignoredNamespaces, "")
				c.Delete(tt.resource)

				if tt.expectQueueItem {
					assert.Equal(t, 1, c.queue.Len(), "Expected queue to have 1 item")
					// Verify the queued item is the correct type
					item, _ := c.queue.Get()
					_, ok := item.(handler.ResourceDeleteHandler)
					assert.True(t, ok, "Expected ResourceDeleteHandler in queue")
					c.queue.Done(item)
				} else {
					assert.Equal(t, 0, c.queue.Len(), "Expected queue to be empty")
				}
			},
		)
	}
}

func TestDeleteHandlerWithTombstone(t *testing.T) {
	t.Run(
		"ConfigMap tombstone - should queue the ConfigMap", func(t *testing.T) {
			resetGlobalState()
			options.ReloadOnDelete = "true"
			secretControllerInitialized.Store(true)
			configmapControllerInitialized.Store(true)

			cm := &v1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-cm",
					Namespace: "default",
				},
			}

			c := newTestController([]string{}, "")
			c.Delete(cache.DeletedFinalStateUnknown{Key: "default/test-cm", Obj: cm})

			assert.Equal(t, 1, c.queue.Len(), "Expected queue to have 1 item")
			item, _ := c.queue.Get()
			deleteHandler, ok := item.(handler.ResourceDeleteHandler)
			assert.True(t, ok, "Expected ResourceDeleteHandler in queue")
			assert.Equal(t, cm, deleteHandler.Resource, "Expected the ConfigMap from the tombstone")
			c.queue.Done(item)
		},
	)

	t.Run(
		"ConfigMap tombstone in ignored namespace - should not queue", func(t *testing.T) {
			resetGlobalState()
			options.ReloadOnDelete = "true"
			secretControllerInitialized.Store(true)
			configmapControllerInitialized.Store(true)

			cm := &v1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-cm",
					Namespace: "kube-system",
				},
			}

			c := newTestController([]string{"kube-system"}, "")
			c.Delete(cache.DeletedFinalStateUnknown{Key: "kube-system/test-cm", Obj: cm})

			assert.Equal(t, 0, c.queue.Len(), "Expected queue to be empty")
		},
	)

	t.Run(
		"Namespace tombstone - should remove namespace from cache", func(t *testing.T) {
			resetGlobalState()
			storeSelectedNamespaces([]string{"ns-1", "ns-to-delete"})

			ns := &v1.Namespace{
				ObjectMeta: metav1.ObjectMeta{Name: "ns-to-delete"},
			}

			c := newTestController([]string{}, "env=prod")
			c.Delete(cache.DeletedFinalStateUnknown{Key: "ns-to-delete", Obj: ns})

			assert.NotContains(t, loadSelectedNamespaces(), "ns-to-delete")
			assert.Contains(t, loadSelectedNamespaces(), "ns-1")
		},
	)
}

func TestHandleErr(t *testing.T) {
	t.Run(
		"No error - should forget key", func(t *testing.T) {
			resetGlobalState()
			c := newTestController([]string{}, "")

			key := "test-key"
			// Add key to queue first
			c.queue.Add(key)
			item, _ := c.queue.Get()

			// Handle with no error
			c.handleErr(nil, item)
			c.queue.Done(item)

			// Key should be forgotten (NumRequeues should be 0)
			assert.Equal(t, 0, c.queue.NumRequeues(key))
		},
	)

	t.Run(
		"Error at max retries - should drop key", func(t *testing.T) {
			resetGlobalState()
			c := newTestController([]string{}, "")

			key := "test-key-max"

			// Simulate 5 previous failures (max retries)
			for range 5 {
				c.queue.AddRateLimited(key)
			}

			// After max retries, handleErr should forget the key
			c.handleErr(assert.AnError, key)

			// Key should be forgotten
			assert.Equal(t, 0, c.queue.NumRequeues(key))
		},
	)
}

func TestAddHandlerWithNamespaceEvent(t *testing.T) {
	resetGlobalState()

	c := newTestController([]string{}, "env=prod")

	// When a namespace is added, it should be cached
	ns := &v1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: "new-namespace"},
	}

	c.Add(ns, false)

	assert.Contains(t, loadSelectedNamespaces(), "new-namespace")
	assert.Equal(t, 0, c.queue.Len(), "Namespace add should not queue anything")
}

func TestAddHandlerWithNamespaceFromInitialList(t *testing.T) {
	resetGlobalState()

	c := newTestController([]string{}, "env=prod")

	// Namespaces that already exist arrive in the initial list and must still be cached.
	ns := &v1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: "existing-namespace"},
	}

	c.Add(ns, true)

	assert.Contains(t, loadSelectedNamespaces(), "existing-namespace")
	assert.Equal(t, 0, c.queue.Len(), "Namespace add should not queue anything")
}

func TestDeleteHandlerWithNamespaceEvent(t *testing.T) {
	resetGlobalState()
	storeSelectedNamespaces([]string{"ns-1", "ns-to-delete", "ns-2"})

	c := newTestController([]string{}, "env=prod")
	options.ReloadOnDelete = "true"
	secretControllerInitialized.Store(true)
	configmapControllerInitialized.Store(true)

	ns := &v1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: "ns-to-delete"},
	}

	c.Delete(ns)

	assert.NotContains(t, loadSelectedNamespaces(), "ns-to-delete")
	assert.Contains(t, loadSelectedNamespaces(), "ns-1")
	assert.Contains(t, loadSelectedNamespaces(), "ns-2")
	assert.Equal(t, 0, c.queue.Len(), "Namespace delete should not queue anything")
}

func TestProcessNextItem(t *testing.T) {
	tests := []struct {
		name           string
		handler        *mockResourceHandler
		expectContinue bool
		expectCalls    int
	}{
		{
			name: "Successful handler execution",
			handler: &mockResourceHandler{
				handleErr:   nil,
				enqueueTime: time.Now().Add(-10 * time.Millisecond),
			},
			expectContinue: true,
			expectCalls:    1,
		},
		{
			name: "Handler returns error",
			handler: &mockResourceHandler{
				handleErr:   errors.New("test error"),
				enqueueTime: time.Now().Add(-10 * time.Millisecond),
			},
			expectContinue: true,
			expectCalls:    1,
		},
	}

	for _, tt := range tests {
		t.Run(
			tt.name, func(t *testing.T) {
				resetGlobalState()
				c := newTestController([]string{}, "")

				c.queue.Add(tt.handler)

				result := c.processNextItem()

				assert.Equal(t, tt.expectContinue, result)
				assert.Equal(t, tt.expectCalls, tt.handler.handleCalls)
			},
		)
	}
}

func TestProcessNextItemRecordsHandlerErrorsOnce(t *testing.T) {
	tests := []struct {
		name          string
		handleErr     error
		wantErrorType string
		wantResult    string
		wantRetries   float64
		wantRequeues  int
	}{
		{
			name:          "retryable error is requeued",
			handleErr:     errors.New("webhook returned status 503 Service Unavailable"),
			wantErrorType: "handler_error",
			wantRetries:   1,
			wantRequeues:  1,
		},
		{
			name:          "non-retryable error is dropped",
			handleErr:     fmt.Errorf("%w: webhook returned status 401 Unauthorized", handler.ErrNotRetryable),
			wantErrorType: "webhook_non_retryable",
			wantResult:    "dropped",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetGlobalState()
			c := newTestController([]string{}, "")
			h := &mockResourceHandler{handleErr: tt.handleErr, enqueueTime: time.Now()}
			c.queue.Add(h)

			assert.True(t, c.processNextItem())

			for _, errorType := range []string{"handler_error", "webhook_non_retryable"} {
				want := 0.0
				if errorType == tt.wantErrorType {
					want = 1
				}
				assert.Equal(t, want, counterValue(t, c.collectors.ErrorsTotal.WithLabelValues(errorType)), errorType)
			}
			for _, result := range []string{"success", "dropped"} {
				want := 0.0
				if result == tt.wantResult {
					want = 1
				}
				assert.Equal(t, want, counterValue(t, c.collectors.EventsProcessed.WithLabelValues("unknown", "configmaps", result)), result)
			}
			assert.Equal(t, 1.0, counterValue(t, c.collectors.ReconcileTotal.WithLabelValues("error")))
			assert.Equal(t, 0.0, counterValue(t, c.collectors.ReconcileTotal.WithLabelValues("success")))
			assert.Equal(t, tt.wantRetries, counterValue(t, c.collectors.RetriesTotal))
			assert.Equal(t, tt.wantRequeues, c.queue.NumRequeues(h))
		})
	}
}

func counterValue(t *testing.T, c prometheus.Counter) float64 {
	t.Helper()
	registry := prometheus.NewRegistry()
	registry.MustRegister(c)
	families, err := registry.Gather()
	assert.NoError(t, err)
	if len(families) == 0 {
		return 0
	}
	return families[0].GetMetric()[0].GetCounter().GetValue()
}

func TestProcessNextItemQueueShutdown(t *testing.T) {
	resetGlobalState()
	c := newTestController([]string{}, "")

	c.queue.ShutDown()

	result := c.processNextItem()
	assert.False(t, result, "Should return false when queue is shutdown")
}

func TestMarkIgnoredResourcesInitialized(t *testing.T) {
	tests := []struct {
		name              string
		resourcesToIgnore []string
		wantSecrets       bool
		wantConfigmaps    bool
	}{
		{name: "nothing ignored", resourcesToIgnore: nil, wantSecrets: false, wantConfigmaps: false},
		{name: "configmaps ignored", resourcesToIgnore: []string{"configMaps"}, wantSecrets: false, wantConfigmaps: true},
		{name: "secrets ignored", resourcesToIgnore: []string{"secrets"}, wantSecrets: true, wantConfigmaps: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetGlobalState()
			original := options.ResourcesToIgnore
			options.ResourcesToIgnore = tt.resourcesToIgnore
			defer func() { options.ResourcesToIgnore = original }()

			markIgnoredResourcesInitialized()

			assert.Equal(t, tt.wantSecrets, secretControllerInitialized.Load())
			assert.Equal(t, tt.wantConfigmaps, configmapControllerInitialized.Load())
		})
	}
}

func TestHandlersWithIgnoredResource(t *testing.T) {
	secret := &v1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-secret",
			Namespace: "default",
		},
	}

	tests := []struct {
		name            string
		secretInit      bool
		expectQueueItem bool
	}{
		{
			name:            "Initial list before secret controller started - should not queue",
			secretInit:      false,
			expectQueueItem: false,
		},
		{
			name:            "Secret controller started - should queue",
			secretInit:      true,
			expectQueueItem: true,
		},
	}

	originalIgnore := options.ResourcesToIgnore
	originalCreate := options.ReloadOnCreate
	originalDelete := options.ReloadOnDelete
	originalSync := options.SyncAfterRestart
	defer func() {
		options.ResourcesToIgnore = originalIgnore
		options.ReloadOnCreate = originalCreate
		options.ReloadOnDelete = originalDelete
		options.SyncAfterRestart = originalSync
	}()

	options.ResourcesToIgnore = []string{"configmaps"}
	options.ReloadOnCreate = "true"
	options.ReloadOnDelete = "true"
	options.SyncAfterRestart = false

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, handle := range []func(*Controller){
				func(c *Controller) { c.Add(secret, false) },
				func(c *Controller) { c.Delete(secret) },
			} {
				resetGlobalState()
				markIgnoredResourcesInitialized()
				// Simulate runWorker of the secret controller.
				secretControllerInitialized.Store(tt.secretInit)

				c := newTestController([]string{}, "")
				handle(c)

				if tt.expectQueueItem {
					assert.Equal(t, 1, c.queue.Len(), "Expected queue to have 1 item")
				} else {
					assert.Equal(t, 0, c.queue.Len(), "Expected queue to be empty")
				}
			}
		})
	}
}

func TestRecoverPausedDeployments(t *testing.T) {
	expiredAt := time.Now().Add(-6 * time.Minute).Format(time.RFC3339)
	newPaused := func(ns, name string) *appsv1.Deployment {
		return &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: ns,
				Annotations: map[string]string{
					options.PauseDeploymentTimeAnnotation: expiredAt,
					options.PauseDeploymentAnnotation:     "5m",
				},
			},
			Spec: appsv1.DeploymentSpec{Paused: true},
		}
	}

	t.Run("reuses selectedNamespacesCache and ignoredNamespaces without listing namespaces", func(t *testing.T) {
		resetGlobalState()
		storeSelectedNamespaces([]string{"prod", "prod-ignored"})
		fakeClient := testclient.NewClientset(
			newPaused("prod", "d1"),
			newPaused("prod-ignored", "d2"),
			newPaused("dev", "d3"),
		)
		fakeClient.PrependReactor("list", "namespaces", func(clienttesting.Action) (bool, runtime.Object, error) {
			t.Fatal("Namespaces().List must not be called; recovery should reuse selectedNamespacesCache")
			return true, nil, nil
		})

		ctrl := &Controller{
			client:            fakeClient,
			namespace:         metav1.NamespaceAll,
			resource:          "configmaps",
			ignoredNamespaces: []string{"prod-ignored"},
			namespaceSelector: "env=prod",
		}
		RecoverPausedDeployments(context.Background(), []*Controller{ctrl})

		for _, tc := range []struct {
			ns, name   string
			wantPaused bool
		}{
			{"prod", "d1", false},
			{"prod-ignored", "d2", true},
			{"dev", "d3", true},
		} {
			got, err := fakeClient.AppsV1().Deployments(tc.ns).Get(context.Background(), tc.name, metav1.GetOptions{})
			assert.NoError(t, err)
			assert.Equal(t, tc.wantPaused, got.Spec.Paused, "%s/%s", tc.ns, tc.name)
		}
	})

	t.Run("deduplicates scoped namespaces across controllers and skips webhook mode", func(t *testing.T) {
		origWebhook := options.WebhookUrl
		t.Cleanup(func() { options.WebhookUrl = origWebhook })

		fakeClient := testclient.NewClientset(
			newPaused("team-a", "da"),
			newPaused("team-b", "db"),
			newPaused("other", "do"),
		)
		listCounts := map[string]int{}
		fakeClient.PrependReactor("list", "deployments", func(a clienttesting.Action) (bool, runtime.Object, error) {
			listCounts[a.GetNamespace()]++
			return false, nil, nil
		})

		controllers := []*Controller{
			{client: fakeClient, namespace: "team-a", resource: "configmaps"},
			{client: fakeClient, namespace: "team-a", resource: "secrets"},
			{client: fakeClient, namespace: "team-b", resource: "configmaps"},
		}

		options.WebhookUrl = "https://example.invalid/webhook"
		RecoverPausedDeployments(context.Background(), controllers)
		assert.Empty(t, listCounts, "should skip listing deployments when webhook-url is set")

		options.WebhookUrl = ""
		RecoverPausedDeployments(context.Background(), controllers)
		assert.Equal(t, map[string]int{"team-a": 1, "team-b": 1}, listCounts)

		for _, tc := range []struct {
			ns, name   string
			wantPaused bool
		}{
			{"team-a", "da", false},
			{"team-b", "db", false},
			{"other", "do", true},
		} {
			got, err := fakeClient.AppsV1().Deployments(tc.ns).Get(context.Background(), tc.name, metav1.GetOptions{})
			assert.NoError(t, err)
			assert.Equal(t, tc.wantPaused, got.Spec.Paused, "%s/%s", tc.ns, tc.name)
		}
	})
}
