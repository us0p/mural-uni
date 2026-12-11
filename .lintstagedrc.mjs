// lint-staged: checks run on staged files only, from the pre-commit hook.
import path from "node:path";

const front = "college-front";
const relToFront = (files) =>
  files.map((f) => JSON.stringify(path.relative(path.resolve(front), f))).join(" ");

export default {
  // Go: format (gofumpt + goimports) then lint (incl. gosec) affected packages.
  "college-api-go/**/*.go": (files) => `./scripts/go-lint-staged.sh ${files.map((f) => JSON.stringify(f)).join(" ")}`,

  // go.mod changes must stay tidy.
  "college-api-go/go.{mod,sum}": () => "bash -c 'cd college-api-go && go mod tidy -diff'",

  // Frontend: existing ESLint flat config, autofix where possible.
  "college-front/**/*.{ts,tsx,js,jsx,mjs}": (files) =>
    `pnpm --dir ${front} exec eslint --fix --max-warnings=0 --no-warn-ignored ${relToFront(files)}`,

  // GitHub Actions workflows: syntax, expressions, and shellcheck of run: steps.
  ".github/workflows/*.{yml,yaml}": (files) => `.bin/actionlint ${files.map((f) => JSON.stringify(f)).join(" ")}`,

  // Shell scripts must stay executable-safe.
  "{scripts/**/*.sh,deploy.sh}": (files) => files.map((f) => `bash -n ${JSON.stringify(f)}`),
};
