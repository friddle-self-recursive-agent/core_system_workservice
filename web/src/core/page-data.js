const common = ['schemeKinds', 'writeGate'];
const approvalFields = ['drafts', 'events', 'inbox', 'objects', 'proposals', 'runs'];

const fieldsByRoute = {
  welcome: [...approvalFields, 'sessions', 'tasks'],
  service: [...approvalFields, 'sessions', 'tasks'],
  approvals: approvalFields,
  inbox: approvalFields,
  approval: approvalFields,
  'approval-revise': ['drafts'],
  events: ['eventTypes', 'events', 'inbox', 'objects'],
  event: ['eventTypes', 'events', 'inbox', 'objects'],
  proposals: ['drafts'],
  prop: ['drafts'],
  tasks: ['inbox', 'proposals', 'runs', 'sessions'],
  task: ['inbox', 'proposals', 'runs', 'sessions', 'tasks'],
  report: ['inbox', 'proposals', 'runs', 'sessions', 'tasks'],
  workflows: ['runs'],
  wf: ['events', 'objects', 'runs'],
  docs: ['objects'],
  doc: ['drafts', 'events', 'objects'],
  tags: ['objects'],
  tree: ['events', 'objects'],
  s: ['drafts', 'events', 'objects', 'runs', 'tasks'],
  network: ['objects'],
  connectors: ['deliveries', 'objects', 'runs'],
  audit: ['codeAudit'],
  biz: ['objects'],
  session: ['drafts', 'events', 'objects', 'runs', 'tasks'],
  chatlist: ['objects'],
  chat: ['drafts', 'events', 'objects', 'runs', 'tasks'],
  headless: ['events', 'objects', 'runs'],
};

const approvalKinds = ['Agent', 'ServiceDesc', 'Workflow', 'DocumentDiff', 'Proposal', 'Task', 'VerifyReport'];
const kindsByRoute = {
  welcome: approvalKinds, service: approvalKinds,
  approvals: approvalKinds, inbox: approvalKinds, approval: approvalKinds,
  events: ['Agent', 'Workflow', 'ServiceDesc'],
  event: ['Agent', 'Workflow', 'ServiceDesc'],
  network: ['Provider', 'MirrorSource'],
  wf: ['Agent', 'ConnectorOps', 'Workflow', 'ServiceDesc', 'ServiceInstance', 'Provider'],
  connectors: ['ConnectorOps', 'Provider', 'WorkService', 'Workflow'],
  session: ['Agent', 'ChatMode', 'Workflow', 'ServiceDesc', 'ServiceInstance', 'Template'],
  chat: ['Agent', 'ChatMode', 'Workflow', 'ServiceDesc', 'ServiceInstance', 'Template'],
  chatlist: ['Agent'],
  headless: ['Agent', 'Workflow', 'ServiceDesc', 'SessionLog'],
};

export function snapshotQueryOf(route, params = {}) {
  if (route === 'login' || route === 'setup') return '';
  if (route === 'activity' && params.dimension === 'approvals') route = 'approvals';
  let extra = fieldsByRoute[route] || [];
  let kinds = kindsByRoute[route];
  if (route === 'obj' || route === 'objlist') {
    extra = params.name ? ['drafts', 'events', 'objects', 'runs', 'tasks'] : [];
    if (params.name) kinds = [params.kind, 'Agent', 'ConnectorOps', 'Workflow', 'ServiceDesc', 'ServiceInstance', 'Provider'];
  }
  const query = new URLSearchParams({ fields: [...new Set([...common, ...extra])].join(',') });
  if (kinds) query.set('objectKinds', [...new Set(kinds)].join(','));
  return query.toString();
}
