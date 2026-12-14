# The Jenkins of test/e2e/backtest-jenkins.sh: the LTS, its plugins pinned
# by version (plugins.txt), and jq, which the recipes need. The digest is the
# tag 2.580.3-lts-jdk21's, as Docker Hub's tags API gave it on 2026-12-14
# (hub.docker.com/v2/repositories/jenkins/jenkins/tags).
FROM jenkins/jenkins:2.580.3-lts-jdk21@sha256:161ec15b027ea80911256552191034bf2aaede1aa39dd06ca1fef60d9b585be5
USER root
RUN apt-get update && apt-get install -y --no-install-recommends jq && rm -rf /var/lib/apt/lists/*
USER jenkins
COPY plugins.txt /usr/share/jenkins/ref/plugins.txt
RUN jenkins-plugin-cli --plugin-file /usr/share/jenkins/ref/plugins.txt
