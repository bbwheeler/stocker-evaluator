.PHONY: proto proto-protoc tidy run build docker-up docker-down podman-up podman-down podman-build quadlet-install quadlet-build quadlet-enable

tidy:
	go mod tidy

quadlet-install:
	./deploy/install.sh

quadlet-build:
	podman build --no-cache -f Containerfile -t localhost/stocker-evaluator:latest ..

quadlet-enable: quadlet-build
	systemctl --user daemon-reload
	systemctl --user start stocker-evaluator-build.service