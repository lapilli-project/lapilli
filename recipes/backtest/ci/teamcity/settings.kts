// Backtests the alert rules a pull request on GitHub changes, on TeamCity:
// recipes/backtest/ci/teamcity/README.md. Goes at .teamcity/settings.kts.
import jetbrains.buildServer.configs.kotlin.*
import jetbrains.buildServer.configs.kotlin.buildSteps.script

version = "2025.03"

project {
    buildType(Backtest)
}

object Backtest : BuildType({
    name = "Backtest the alert rules"

    vcs {
        root(DslContext.settingsRoot)
    }

    // Add the Pull Requests build feature for your host here: it gives
    // teamcity.pullRequest.number and teamcity.pullRequest.target.branch,
    // and its "By authors" filter is what keeps forks out.

    params {
        password("env.BACKTEST_TOKEN", "credentialsJSON:00000000-0000-4000-8000-000000000000")
        // As environment variables, never written into the script:
        // TeamCity puts a %parameter%'s value into a script's text, and a
        // branch's name can hold $(...).
        param("env.PR", "%teamcity.pullRequest.number%")
        param("env.TARGET_BRANCH", "%teamcity.pullRequest.target.branch%")
    }

    steps {
        script {
            name = "Backtest the alert rules"
            scriptContent = """
                set -eu
                export LAPILLI_VERSION=v0.76.2 PATHS=alerts INCIDENTS=incidents.yaml GITHUB_REPO=example/monitoring
                umask 077
                GITHUB_TOKEN_FILE=${'$'}(command -p mktemp)
                printf '%s' "${'$'}BACKTEST_TOKEN" > "${'$'}GITHUB_TOKEN_FILE"
                unset BACKTEST_TOKEN
                export GITHUB_TOKEN_FILE
                # For a commit status of its own:
                # export STATUS=true STATUS_SHA="%build.vcs.number%"
                /bin/sh ci/backtest/github.sh --prometheus https://prometheus.example.com --since 14d
            """.trimIndent()
        }
    }
})
