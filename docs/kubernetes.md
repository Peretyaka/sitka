# Kubernetes

You need Helm and an Ingress or Gateway API controller that passes HTTP/2 to the service.

```sh
helm install sitka oci://ghcr.io/peretyaka/charts/sitka --set publicUrl=https://vpn.example.com \
  --set ingress.enabled=true --set ingress.tlsSecret=vpn-tls
```

The chart and the images `sitka-api`, `sitka-coordinator` and `sitka-node` of the same version are in GitHub Packages,
for amd64 and arm64. To use your own registry, copy the images there and set `image.registry`.

Helm then shows how to create an administrator and open the panel. All parameters are described in
[values.yaml](../deploy/helm/sitka/values.yaml). The main ones:

- **Database.** By default the chart runs its own. For yours: `database.bundled=false`,
  `database.external.*` and a Secret with the passwords in `secrets.existingSecret`.
- **Relay.** Port 3478 udp+tcp is a separate Service of type LoadBalancer. If its address differs from the one
  in `publicUrl`, set `relay.host`. The load balancer must keep the addresses of clients, or there will be no
  direct connections. If it cannot, turn on `relay.hostPort`.
- **ingress-nginx** needs TLS and the annotation `nginx.ingress.kubernetes.io/backend-protocol: GRPC` in
  `ingress.coordinatorAnnotations`. The chart is tested with Traefik only.
- **The admin panel over the VPN, a gateway for routers, access to services of the cluster**: see `nodes`.
  The namespace must allow `NET_ADMIN` and `hostPath` (the `privileged` level of Pod Security).
- **Argo CD** and `helm template` do not see generated passwords, so they need `secrets.existingSecret`.

`helm uninstall` leaves the volumes of the bundled database and of the nodes, and the Secret with the passwords:
installing again under the same name brings the data back.
