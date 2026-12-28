//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/testcontainers/testcontainers-go"
)

// kind runs Kubernetes in containers of Docker; its version decides the one
// of Kubernetes.
const kind = "sigs.k8s.io/kind@v0.33.0"

// The images of the services of the cluster, loaded from the machine.
const (
	k8sPostgresImage = "postgres:16-alpine"
	k8sRedisImage    = "redis:7-alpine"
)

// k8sServices are the database and Redis of the projects, in the namespace of
// each one, under the names config.env gives them.
func k8sServices(database string) string {
	return `apiVersion: apps/v1
kind: Deployment
metadata: {name: postgres}
spec:
  selector: {matchLabels: {app: postgres}}
  template:
    metadata: {labels: {app: postgres}}
    spec:
      containers:
        - name: postgres
          image: ` + k8sPostgresImage + `
          env:
            - {name: POSTGRES_PASSWORD, value: password}
            - {name: POSTGRES_DB, value: ` + database + `}
          readinessProbe:
            exec: {command: [pg_isready, -h, 127.0.0.1, -U, postgres, -d, ` + database + `]}
            periodSeconds: 2
---
apiVersion: v1
kind: Service
metadata: {name: postgres}
spec:
  selector: {app: postgres}
  ports: [{port: 5432}]
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: redis}
spec:
  selector: {matchLabels: {app: redis}}
  template:
    metadata: {labels: {app: redis}}
    spec:
      containers:
        - {name: redis, image: ` + k8sRedisImage + `}
---
apiVersion: v1
kind: Service
metadata: {name: redis}
spec:
  selector: {app: redis}
  ports: [{port: 6379}]
`
}

// TestKubernetesLive deploys projects with the manifests of deploy/k8s and
// make k8s-deploy on a cluster of kind, with a kubeconfig of its own: the
// contexts of the machine are never used. Each project goes in a namespace,
// with a PostgreSQL and a Redis: the Job of the migrations runs first, then
// the pods of the app, as their users, on a read-only filesystem, become
// ready; a second version runs the migrations again and replaces the pods;
// a migration that fails stops make k8s-deploy before the app; make
// k8s-delete removes them.
func (suite *e2eTestSuite) TestKubernetesLive() {
	testcontainers.SkipIfProviderIsNotHealthy(suite.T())
	_, full := suite.messagingProjects()

	bin := suite.T().TempDir()
	res := suite.execEnv(suite.workDir, []string{"GOBIN=" + bin}, suite.realGo, "install", kind)
	suite.Require().Zero(res.code, res.out)
	kindCLI := filepath.Join(bin, "kind")

	kubeconfig := filepath.Join(suite.T().TempDir(), "kubeconfig")
	const cluster = "shipwave-e2e"
	suite.T().Cleanup(func() {
		_ = suite.exec(suite.workDir, kindCLI, "delete", "cluster", "--name", cluster, "--kubeconfig", kubeconfig)
	})
	res = suite.exec(suite.workDir, kindCLI, "create", "cluster", "--name", cluster, "--kubeconfig", kubeconfig, "--wait", "3m")
	suite.Require().Zero(res.code, res.out)
	for _, image := range []string{k8sPostgresImage, k8sRedisImage} {
		res = suite.exec(suite.workDir, "docker", "pull", "-q", image)
		suite.Require().Zero(res.code, res.out)
	}

	k := &kubeCluster{suite: suite, kind: kindCLI, name: cluster, kubeconfig: kubeconfig}
	for _, image := range []string{k8sPostgresImage, k8sRedisImage} {
		k.loadImage(suite.workDir, image)
	}
	for dir, migrated := range map[string][]string{
		suite.basic: {"no migration to apply"},
		full:        {"/u create_messaging_tables", "/u auth_tables"},
	} {
		suite.Run(filepath.Base(dir), func() {
			k.deploy(dir, migrated, migrated[0] != "no migration to apply")
		})
	}
}

type kubeCluster struct {
	suite      *e2eTestSuite
	kind       string
	name       string
	kubeconfig string
}

func (k *kubeCluster) env(extra ...string) []string {
	return append([]string{"KUBECONFIG=" + k.kubeconfig}, extra...)
}

func (k *kubeCluster) kubectl(dir string, args ...string) result {
	return k.suite.execEnv(dir, k.env(), "kubectl", args...)
}

// image tags the image of make docker-build as name:version, and loads it in
// the cluster.
func (k *kubeCluster) load(dir, from, to string) {
	suite := k.suite
	if from != to {
		res := suite.exec(dir, "docker", "tag", from, to)
		suite.Require().Zero(res.code, res.out)
		suite.T().Cleanup(func() { _ = suite.exec(dir, "docker", "rmi", to) })
	}
	k.loadImage(dir, to)
}

// loadImage loads an image of the machine in the nodes of the cluster, for
// their platform alone: kind load docker-image fails on the images of more
// than one platform of the containerd store of Docker.
func (k *kubeCluster) loadImage(dir, image string) {
	suite := k.suite
	archive := filepath.Join(suite.T().TempDir(), "image.tar")
	res := suite.exec(dir, "docker", "save", "--platform", "linux/"+runtime.GOARCH, "-o", archive, image)
	suite.Require().Zero(res.code, res.out)
	res = suite.exec(dir, k.kind, "load", "image-archive", archive, "--name", k.name)
	suite.Require().Zero(res.code, res.out)
}

func (k *kubeCluster) deploy(dir string, migrated []string, hasMigrations bool) {
	suite := k.suite
	project := filepath.Base(dir)
	image := "e2e-k8s-" + project

	// the secrets of the project, and the database of the cluster without TLS
	k8s := filepath.Join(dir, "deploy", "k8s")
	configPath := filepath.Join(k8s, "config.env")
	config, err := os.ReadFile(configPath)
	suite.Require().NoError(err)
	suite.T().Cleanup(func() {
		_ = os.WriteFile(configPath, config, 0o644)
		_ = os.Remove(filepath.Join(k8s, "secrets.env"))
		_ = os.Remove(filepath.Join(k8s, "migrate", "secrets.env"))
		_ = os.RemoveAll(filepath.Join(dir, "tmp", "k8s"))
	})
	suite.Require().Contains(string(config), "\nDATABASE_SSL_MODE=require\n")
	suite.Require().NoError(os.WriteFile(configPath,
		[]byte(strings.Replace(string(config), "\nDATABASE_SSL_MODE=require\n", "\nDATABASE_SSL_MODE=disable\n", 1)), 0o644))
	suite.Require().NoError(os.WriteFile(filepath.Join(k8s, "secrets.env"),
		[]byte("DATABASE_PASS=password\nREDIS_PASSWORD=\nSMTP_PASSWORD=\nRABBITMQ_URL=\n"), 0o644))
	migrateURL := func(password string) []byte {
		return []byte("DATABASE_MIGRATE_URL=postgres://postgres:" + password + "@postgres:5432/" + project + "?sslmode=disable\n")
	}

	// make k8s-deploy refuses to run without the secrets
	res := suite.execEnv(dir, k.env(), "make", "k8s-deploy")
	suite.NotZero(res.code, res.out)
	suite.Contains(res.out, "deploy/k8s/migrate/secrets.env is missing: copy deploy/k8s/migrate/secrets.env.example")
	suite.Require().NoError(os.WriteFile(filepath.Join(k8s, "migrate", "secrets.env"), migrateURL("password"), 0o644))

	res = suite.execEnv(dir, []string{"IMAGE=" + image, "VERSION=e2e"}, "make", "docker-build")
	suite.Require().Zero(res.code, res.out)
	suite.T().Cleanup(func() { _ = suite.exec(dir, "docker", "rmi", image+":e2e", image+"-migrate:e2e") })
	for _, name := range []string{image, image + "-migrate"} {
		k.load(dir, name+":e2e", name+":e2e")
	}

	res = k.kubectl(dir, "create", "namespace", project)
	suite.Require().Zero(res.code, res.out)
	res = k.kubectl(dir, "config", "set-context", "--current", "--namespace", project)
	suite.Require().Zero(res.code, res.out)
	services := filepath.Join(suite.T().TempDir(), "services.yaml")
	suite.Require().NoError(os.WriteFile(services, []byte(k8sServices(project)), 0o644))
	res = k.kubectl(dir, "apply", "-f", services)
	suite.Require().Zero(res.code, res.out)
	for _, service := range []string{"postgres", "redis"} {
		res = k.kubectl(dir, "rollout", "status", "deployment/"+service, "--timeout=3m")
		suite.Require().Zero(res.code, res.out)
	}

	// the Service of the database answers a moment after its pod is ready
	deadline := time.Now().Add(time.Minute)
	for {
		res = k.kubectl(dir, "exec", "deployment/postgres", "--", "pg_isready", "-h", "postgres", "-U", "postgres")
		if res.code == 0 {
			break
		}
		suite.Require().True(time.Now().Before(deadline), "the Service of the database:\n%s", res.out)
		time.Sleep(time.Second)
	}

	deploy := func(version string) result {
		return suite.execEnv(dir, k.env("IMAGE="+image, "VERSION="+version), "make", "k8s-deploy")
	}
	jsonpath := func(resource, path string) string {
		res := k.kubectl(dir, "get", resource, "-o", "jsonpath="+path)
		suite.Require().Zero(res.code, res.out)
		return res.out
	}

	res = deploy("e2e")
	suite.Require().Zero(res.code, res.out)
	for _, line := range migrated {
		suite.Contains(res.out, line, "the logs of the migrations")
	}
	suite.Contains(res.out, `deployment "`+project+`" successfully rolled out`)
	suite.Equal("2", jsonpath("deployment/"+project, "{.status.readyReplicas}"), "/readyz: the database and Redis are up")
	pods := k.kubectl(dir, "get", "pods", "-l", "app.kubernetes.io/name="+project, "-o", "jsonpath={.items[0].metadata.name}")
	suite.Require().Zero(pods.code, pods.out)
	logs := k.kubectl(dir, "logs", pods.out)
	suite.Require().Zero(logs.code, logs.out)
	suite.Contains(strings.SplitN(logs.out, "\n", 2)[0], `"msg":"starting","version":"e2e"`, "JSON, with the version")
	suite.NotContains(logs.out, `"level":"ERROR"`)

	// a new version: the migrations run again, then the pods are replaced
	for _, name := range []string{image, image + "-migrate"} {
		k.load(dir, name+":e2e", name+":e2e2")
	}
	res = deploy("e2e2")
	suite.Require().Zero(res.code, res.out)
	suite.Contains(res.out, `job.batch "`+project+`-migrate" deleted`, "the Job of the last run")
	suite.Equal(image+":e2e2", jsonpath("deployment/"+project, "{.spec.template.spec.containers[0].image}"))
	suite.Equal(image+"-migrate:e2e2", jsonpath("job/"+project+"-migrate", "{.spec.template.spec.containers[0].image}"))
	suite.Equal("2", jsonpath("deployment/"+project, "{.status.readyReplicas}"))

	// a migration that fails stops the deploy before the app (the basic
	// project has none: its Job does not reach the database)
	if hasMigrations {
		suite.migrationFails(k, dir, project, image, migrateURL)
	}
	suite.migrationImageMissing(k, dir, project, image)

	res = suite.execEnv(dir, k.env(), "make", "k8s-delete")
	suite.Require().Zero(res.code, res.out)
	res = k.kubectl(dir, "get", "deployment,service,poddisruptionbudget,job,configmap,secret,pod",
		"-l", "app.kubernetes.io/part-of="+project, "-o", "name")
	suite.Require().Zero(res.code, res.out)
	suite.Empty(strings.TrimSpace(res.out), "make k8s-delete leaves nothing of the app, nor of its earlier versions")
}

func (suite *e2eTestSuite) migrationFails(k *kubeCluster, dir, project, image string, migrateURL func(string) []byte) {
	k8s := filepath.Join(dir, "deploy", "k8s")
	suite.Require().NoError(os.WriteFile(filepath.Join(k8s, "migrate", "secrets.env"), migrateURL("wrong"), 0o644))
	res := suite.execEnv(dir, k.env("IMAGE="+image, "VERSION=e2e"), "make", "k8s-deploy")
	suite.NotZero(res.code, res.out)
	suite.Contains(res.out, "the migrations failed")
	suite.Contains(res.out, "password authentication failed", "the logs of the Job")
	res = k.kubectl(dir, "get", "deployment/"+project, "-o", "jsonpath={.spec.template.spec.containers[0].image}")
	suite.Require().Zero(res.code, res.out)
	suite.Equal(image+":e2e2", res.out, "the app is left as it was")
}

// migrationImageMissing deploys a version whose images the cluster cannot
// pull: make k8s-deploy fails as soon as the pod of the Job is in
// ImagePullBackOff, not at the deadline of the Job (10 minutes), deletes the
// Job and leaves the app as it was.
func (suite *e2eTestSuite) migrationImageMissing(k *kubeCluster, dir, project, image string) {
	began := time.Now()
	res := suite.execEnv(dir, k.env("IMAGE="+image, "VERSION=missing"), "make", "k8s-deploy")
	suite.NotZero(res.code, res.out)
	suite.Less(time.Since(began), 2*time.Minute, "it does not wait for the deadline of the Job")
	suite.Contains(res.out, "the migrations cannot start: the pod of the Job is waiting on ImagePullBackOff")
	suite.Contains(res.out, image+"-migrate:missing: ImagePullBackOff", "the image and the reason")
	res = k.kubectl(dir, "get", "job/"+project+"-migrate", "--ignore-not-found", "-o", "name")
	suite.Require().Zero(res.code, res.out)
	suite.Empty(strings.TrimSpace(res.out), "the Job is deleted")
	res = k.kubectl(dir, "get", "deployment/"+project, "-o", "jsonpath={.spec.template.spec.containers[0].image}")
	suite.Require().Zero(res.code, res.out)
	suite.Equal(image+":e2e2", res.out, "the app is left as it was")
}
