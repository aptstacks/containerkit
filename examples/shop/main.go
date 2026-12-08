// Command shop brings up a two-service stack defined in Go, checks it, and
// tears it down. It needs a running Docker daemon.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	ck "github.com/aptstacks/containerkit"
)

func main() {
	ctx := context.Background()
	cli, err := ck.Connect()
	if err != nil {
		log.Fatal(err)
	}
	defer cli.Close()

	// An image built from a Dockerfile written in Go.
	api := ck.NewContainer("api").
		Image("shop/api:dev").
		Build(ck.NewImageBuild("").Dockerfile(ck.NewDockerfile().
			From("busybox:1.37").
			Run("mkdir -p /www && echo '{\"ok\":true}' > /www/health").
			Expose(8080).
			Cmd("httpd", "-f", "-p", "8080", "-h", "/www"))).
		Network("back").
		Port(8080, 8080).
		Healthcheck(ck.HealthCheck{Cmd: []string{"wget", "-q", "-O-", "localhost:8080/health"}, Interval: 2 * time.Second, Retries: 10}).
		DependsOnHealthy("db")

	db := ck.NewContainer("db").
		Image("postgres:17-alpine").
		Env("POSTGRES_PASSWORD", "example").
		Volume("pgdata", "/var/lib/postgresql/data").
		Network("back").
		Healthcheck(ck.HealthCheck{Shell: "pg_isready -U postgres", Interval: 2 * time.Second, Retries: 15})

	proj := ck.NewProject("shop").Service(api).Service(db)

	// The same project as a compose file, no daemon needed.
	yaml, err := proj.YAML()
	if err != nil {
		log.Fatal(err)
	}
	os.Stdout.Write(yaml)

	stack, err := cli.Stacks().Bind(proj)
	if err != nil {
		log.Fatal(err)
	}
	defer stack.Down(ctx, ck.StackDownOptions{RemoveVolumes: true})
	if err := stack.Up(ctx, ck.StackUpOptions{Build: true, Wait: true, WaitTimeout: 2 * time.Minute}); err != nil {
		log.Fatal(err)
	}

	// A Compose service is also an Engine container.
	ctr, err := stack.Container(ctx, "db")
	if err != nil {
		log.Fatal(err)
	}
	res, err := ctr.Exec(ctx, "psql", "-U", "postgres", "-tAc", "select version()")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Print("db: ", res.Stdout)
}
