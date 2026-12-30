// Labels and help texts of the sidecar's field descriptors, keyed by the
// descriptor id (F2.2 requirement 7). A missing entry falls back to the YAML key; desktop/test/inspector-text.test.ts makes gaps visible
// against the recorded catalogue (test/fixtures/node-types.json).

export interface FieldText {
  label: string
  help: string
}

const ENV_WARNING = 'Never type secrets here: environment values belong outside the graph (env_allowlist, environment_refs).'

// Secret bindings are shown only: the engine refuses an edit of one (secrets_read_only).
const SECRETS_READ_ONLY = 'The editor shows this and does not change it: edit the graph file as text.'

const en: Record<string, FieldText> = {
  'shell.config.command': { label: 'Command', help: 'The program to run, as a path or a name on PATH. It runs without a shell: no pipes, globbing or variable expansion.' },
  'shell.config.args': { label: 'Arguments', help: 'Passed to the command one by one, exactly as written.' },
  'shell.config.args.item': { label: 'Argument', help: 'One argument, passed literally.' },
  'shell.config.cwd': { label: 'Working directory', help: 'Where the command runs. Empty means the directory tarmind was started in.' },
  'shell.config.isolation': { label: 'Isolation', help: 'none runs in the working directory itself. worktree runs a loop unit in its own Git worktree, where a relative working directory starts at the repository root; this is a separate directory, not a sandbox.' },
  'shell.config.workspace_view': { label: 'Files it reads', help: 'source reads the working directory itself. integrated runs a Shell without a loop in a temporary worktree of the base commit plus the isolated units it depends on; what it writes there is discarded.' },
  'shell.config.env_allowlist': { label: 'Inherited environment', help: `Names of environment variables the command may inherit. ${ENV_WARNING}` },
  'shell.config.env_name': { label: 'Variable name', help: 'An environment variable name: no "=" and not TARMIND_ATTEMPT.' },
  'shell.config.env': { label: 'Fixed environment', help: `Variables set to these literal values. ${ENV_WARNING}` },
  'shell.config.input_env': { label: 'Inputs as environment', help: `Passes a declared string input to the command as an environment variable. ${ENV_WARNING}` },
  'shell.config.secret_env': { label: 'Secrets as environment', help: `Maps an environment variable to the NAME of a secret declared in the graph's secrets section. The file never holds the value; the runner provides it. ${SECRETS_READ_ONLY}` },
  'shell.config.secret_name': { label: 'Secret name', help: 'The name of a secret declared in the graph: lowercase letters, digits and underscores.' },
  'shell.config.stdout_json': { label: 'Parse stdout as JSON', help: 'When on, standard output must be JSON and the json output can be declared.' },
  'agent.config.adapter': { label: 'Adapter', help: 'Which coding agent runs this node, for example codex. Whether it is installed is checked when the run starts.' },
  'agent.config.workspace': { label: 'Workspace', help: 'The absolute path of the repository the agent works in. The editor does not open or read it.' },
  'agent.config.task': { label: 'Task', help: 'What the agent is asked to do. Either this text or a declared string input named task, not both.' },
  'agent.config.allowed_paths': { label: 'Allowed paths', help: 'Workspace paths the agent may change. A loop on an agent needs this list.' },
  'agent.config.allowed_paths.item': { label: 'Path', help: 'A path inside the workspace.' },
  'agent.config.context_refs': { label: 'Context references', help: 'References the agent receives as context.' },
  'agent.config.context_refs.item': { label: 'Reference', help: 'One context reference.' },
  'agent.config.environment_refs': { label: 'Environment references', help: `Names of environment entries the agent may use. ${ENV_WARNING}` },
  'agent.config.secret_env': { label: 'Secrets as environment', help: `The sign-in key of the agent program. Left: the variable the program reads. Right: the name of a secret listed in the secrets section of the graph file. The file never holds the key; the app looks it up when the run starts. A key of a connected agent is found by its usual variable name; add any other variable name under Extra variables in Settings, Agents. ${SECRETS_READ_ONLY}` },
  'agent.config.secret_name': { label: 'Secret name', help: 'The name of a secret declared in the graph: lowercase letters, digits and underscores.' },
  'agent.config.environment_refs.item': { label: 'Reference', help: 'One environment reference, by name.' },
  'agent.config.isolation': { label: 'Isolation', help: 'none runs in the workspace itself. worktree runs a loop unit in its own Git worktree; this is a separate directory, not a sandbox.' },
  'agent.config.workspace_view': { label: 'Files it starts from', help: 'source starts from the base commit. integrated, for an isolated loop unit, starts from the base commit plus the isolated units it depends on.' },
  'node.config.policy': { label: 'Policy', help: 'Permissions this node requests: write paths, network, shell and commands. In audit mode, the default, nothing is blocked and only violations the engine can see are recorded; network use is not seen. In enforce mode (policy.mode of the graph) the engine blocks what it can check and refuses to start a run that asks for more. This is not a sandbox. Edit it as YAML.' },
  'node.config.policy.paths': { label: 'Paths', help: 'Path permissions. Only write is supported; reading is never restricted.' },
  'node.config.policy.paths.write': { label: 'Write paths', help: 'Workspace-relative patterns the node may write, such as out/**. An empty list means no writes. A node may only narrow the graph default.' },
  'node.config.policy.paths.write.item': { label: 'Write pattern', help: 'A relative path, or a directory followed by /**.' },
  'node.config.policy.network': { label: 'Network', help: 'off asks that the node use no network. on restricts nothing.' },
  'node.config.policy.shell': { label: 'Shell', help: 'off asks that the node start no external process. on restricts nothing.' },
  'node.config.policy.commands': { label: 'Commands', help: 'Command names or absolute paths the node’s own process may be. An empty list allows none.' },
  'node.config.policy.commands.item': { label: 'Command', help: 'A bare name such as go, or a clean absolute path.' },
  'gate.config.check_id': { label: 'Check id', help: 'A stable name for this check in results and traces (at most 256 bytes).' },
  'gate.config.kind': { label: 'Check kind', help: 'What the Gate compares. Each kind has its own settings below.' },
  'gate.config.command': { label: 'Command check', help: 'Compares two string inputs with diff.' },
  'gate.config.command.command': { label: 'Command', help: 'Fixed by the engine.' },
  'gate.config.command.cwd': { label: 'Working directory', help: 'An absolute, clean path where diff runs.' },
  'gate.config.command.left_input': { label: 'Left input', help: 'A required string input compared on the left.' },
  'gate.config.command.right_input': { label: 'Right input', help: 'A required string input compared on the right.' },
  'gate.config.command.workspace_view': { label: 'Files it reads', help: 'source runs in the working directory itself. integrated runs in a temporary worktree of the base commit plus the isolated units this Gate depends on.' },
  'gate.config.json_predicate': { label: 'JSON predicate', help: 'Checks one field of a JSON input.' },
  'gate.config.json_predicate.input': { label: 'Input', help: 'A required JSON input to check.' },
  'gate.config.json_predicate.field': { label: 'Field path', help: 'The keys leading to the value, outermost first.' },
  'gate.config.json_predicate.field.item': { label: 'Key', help: 'One key of the path.' },
  'gate.config.json_predicate.operator': { label: 'Operator', help: 'eq passes when the value equals the expected one; ne when it differs.' },
  'gate.config.json_predicate.expected': { label: 'Expected value', help: 'A string, number, true, false or null. Use either this or the expected JSON.' },
  'gate.config.json_predicate.expected_json': { label: 'Expected JSON', help: 'The text of one JSON scalar. Use either this or the expected value.' },
  'gate.config.reported_file_scope': { label: 'Reported file scope', help: 'Checks that the files a JSON input reports stay inside the allowed paths.' },
  'gate.config.reported_file_scope.input': { label: 'Input', help: 'A required JSON input listing files.' },
  'gate.config.reported_file_scope.allowed_paths': { label: 'Allowed paths', help: 'Workspace-relative paths the reported files must stay under.' },
  'gate.config.reported_file_scope.allowed_paths.item': { label: 'Path', help: 'A relative path inside the workspace, without "..".' },
  'gate.config.changed_files_scope': { label: 'Changed file scope', help: 'Checks the files the agent actually changed in the workspace.' },
  'gate.config.changed_files_scope.input': { label: 'Input', help: 'A required string or JSON input of the check.' },
  'gate.config.changed_files_scope.allowed_paths': { label: 'Allowed paths', help: 'Workspace-relative paths changes must stay under.' },
  'gate.config.changed_files_scope.allowed_paths.item': { label: 'Path', help: 'A relative path inside the workspace, without "..".' },
  'gate.config.changed_files_scope.mode': { label: 'Mode', help: 'warn records changes outside the paths; deny fails the check.' },
  'gate.config.changed_files_scope.workspace': { label: 'Workspace', help: 'The absolute, clean path of the workspace to inspect.' },
  'gate.config.test_command': { label: 'Test command', help: 'Runs a test command in a loop; exit 0 passes, any other exit fails. It can write files and is not read-only.' },
  'gate.config.test_command.command': { label: 'Command', help: 'The test executable, run without a shell.' },
  'gate.config.test_command.args': { label: 'Arguments', help: 'Passed to the command one by one, exactly as written.' },
  'gate.config.test_command.args.item': { label: 'Argument', help: 'One argument, passed literally.' },
  'gate.config.test_command.cwd': { label: 'Working directory', help: 'An absolute, clean path where the command runs.' },
  'gate.config.test_command.env_allowlist': { label: 'Inherited variables', help: 'Runner environment variables the command may see; nothing else is inherited.' },
  'gate.config.test_command.env_name': { label: 'Variable name', help: 'An environment variable name: no "=" and not TARMIND_ATTEMPT.' },
  'gate.config.test_command.env': { label: 'Variables', help: 'Explicit environment variables for the command.' },
  'gate.config.test_command.side_effects': { label: 'Side effects', help: 'Your declaration, recorded in the check result and not enforced: none, or workspace_writes.' },
  'gate.config.test_command.confinement': { label: 'Confinement', help: 'required runs the command without the network, writing only below its working directory and a temporary directory, and unable to read a fixed list of credential files; where that cannot be done, the run does not start. It needs Linux and is not a sandbox. none or unset adds no limit of its own; an enforced policy of a Shell step also holds its check.' },
  'gate.config.test_command.input': { label: 'Input', help: 'A required string or JSON input that orders the check after the candidate.' },
  'human.config.prompt': { label: 'Prompt', help: 'What the person is asked (at most 1024 bytes).' },
  'human.config.context_inputs': { label: 'Context inputs', help: 'Declared string inputs shown to the person with the prompt (at most 8).' },
  'human.config.context_inputs.item': { label: 'Input', help: 'A declared string input.' },
  'human.config.on_reject': { label: 'On reject', help: 'fail (default) fails the node and the run. continue lets the run go on and publishes the decision "rejected" as a graph output; bind the decision output to a graph output only, never to a node input.' },
  'loop.max_attempts': { label: 'Max attempts', help: 'How many times the node may produce a candidate before the loop gives up (1 to 10).' },
  'loop.baseline': { label: 'Baseline', help: 'Runs the check once before the first attempt and stops the node when it already passes or cannot run.' },
  'loop.baseline.require': { label: 'Required baseline result', help: 'red: the check must fail before any change.' },
  'loop.baseline.golden_patch': { label: 'Golden patch', help: 'Absolute path of a known-good unified diff. It is applied in a temporary worktree at the current commit, and the check must pass there before the first attempt starts.' },
}

export const FIELD_TEXT: Readonly<Record<string, FieldText>> = en

/** The label and help of a descriptor, else the key with no help. */
export function fieldText(id: string, key?: string): FieldText {
  return en[id] ?? { label: key ?? id, help: '' }
}
