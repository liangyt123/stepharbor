#!/usr/bin/env python3
"""Independently specified semantic regression floor, not an equivalence score."""
import argparse
import json
from pathlib import Path

MODULE = 'github.com/liangyt123/stepharbor'
# The expected facts are derived from the original example descriptions (before
# PR 55) and their current Go contracts. They are not generated from audit output.
# Known gaps are explicit; they must never be interpreted as passed assertions.
CASES = {
    'activity-task': (('activity-task', 'check-progress', 'award-points'),
                      ['.Bind', '/src/workflow.GroupedEffectOption'],
                      'Progress eligibility, atomic award and duplicate handling'),
    'agent-harness': (None, ['/plugins/harness.Build', '.Handle.Signal'],
                      'Model/tool/approval loop and stop/limit branches inside plugin'),
    'auto-optimizer': (('trial', 'first', 'second'),
                       ['.BindSearch', '/src/rank.TopK', '/src/workflow.Plan.NewWorker'],
                       ''),
    'automated-testing': (('matrix-graph-node', 'run', None),
                          ['.BindDAG', '.GraphHandle.Submit', '/plugins/executor.SubmitConfirmed'],
                          'Generated matrix dependencies and release/failure gates'),
    'data-driven-workflow': (None, ['/plugins/workflow.BindDAG', '/plugins/workflow.Registry.Register', '/src/service.RegisterGraph'],
                             'Input JSON topology and capability resolution'),
    'deep-research': (('research-graph-node', 'validate', None),
                      ['.BindDAG', '.GraphHandle.Submit'],
                      'Recursive topology generation, shared context and separate tree example'),
    'durable-review': (('review', 'review', None),
                       ['/src/workflow.Await', '/src/httpkit.EventHandler', '/src/workflow.Plan.LoadResult'],
                       'Approval/rejection/timeout branches and restart behavior'),
    'group-chat': (('chat-shard', 'deliver', None), ['.FanOut', '/src/workflow.GroupedEffectOption'],
                   'Shard selection, ordered history and idempotent notification intents'),
    'market-intelligence': (('market-evaluation', 'evaluate', None),
                            ['.BindSearch', '/plugins/retrieval.Strategy.TopK', '/plugins/matching.Matcher.Match'],
                            'Cutoff, retrieval, mechanism, counterevidence and pricing report'),
    'math-discovery': (('math-temp-explore-node', 'investigate', None),
                       ['.BindDAG', '/plugins/search.IterationPlan', '/plugins/cache.Reader.Use', '/plugins/lean.Native.Run'],
                       'External-model DAG expansion, proof evidence and optional provider paths'),
    'model-training': (('training', 'train', None),
                       ['/src/resource.Budget.Acquire', '/src/workflow.Await', '.Handle.Signal'],
                       'Resource admission, external execution receipt and release'),
    'multi-agent': (('agent-role', 'review', None), ['.BindSearch', '/src/workflow.Build'],
                    'Independent role evaluations, consensus and revision condition'),
    'payment': (('payment', 'validate', 'charge'), ['.Handle.Signal', '/src/workflow.GroupedEffectOption'],
                'Separate merchant/channel effects, reconciliation and refund outcomes'),
    'postmatch': (('postmatch', 'normalize', 'moderate'),
                  ['/plugins/matching.Matcher.Match', '/plugins/cache/vectors.VersionedVectors', '/src/operation.Operation.Execute'],
                  'Moderation outcome branches and component ownership'),
    'quickstart': (('greeting', 'normalize', 'default'), ['.RunFlow', '/src/workflow.GoTo', '/src/workflow.Stage.To'],
                   'Branch predicates and result semantics, including empty input'),
    'robot-system1': (('warehouse-cart', 'simulate', 'replay-audit'),
                      ['/src/workflow.Flow', '/src/workflow.Compute', '/src/workflow.Plan.Run',
                       '/src/workflow.WithMaxSteps'],
                      'Synthetic time, scene faults, and policy outcomes are verified by executable Go tests'),
    'room-recommendation': (None, ['/plugins/retrieval.NewStrategy', '/plugins/matching.Matcher.Match', '/src/rank.Select'],
                            'Retrieval and live-status reranking pipeline without durable workflow'),
    'scientific-discovery': (('research-evaluation', 'execute', None),
                             ['.BindSearch', '.BindDAG', '/plugins/budget/sql.NewSQL', '/plugins/executor.SubmitConfirmed'],
                             'Budget reservation/settlement, experiment verification and convergence'),
    'self-ci': (('self-ci-check', 'execute', None), ['.RunSearch', '/src/workflow.Build'],
                'Concrete allowlisted commands, joined exit status and release gate'),
    'streaming-etl': (('etl', 'clean', None), ['/src/operation.New', '/src/workflow.Transform', '/src/resource.NewBudget'],
                      'Batch operation, admission window and result sink'),
    'voice-matching': (None, ['/plugins/matching.New', '/plugins/matching.Matcher.Match', '/src/rank.Select'],
                       'Mutual language compatibility and blocking-list predicates'),
    'voice-room': (('voice-room', 'wait-for-join', None),
                   ['/plugins/storage/gorm.Store.Transact', '/src/workflow.Plan.NewWorker', '/src/workflow.EffectOption'],
                   'Reservation, joins, activation, release, awards and timeout/cancellation'),
}

# Extra semantic requirements: typed API calls alone are insufficient.
PROJECTION = {
    'agent-harness': ('harness-binding', '/plugins/harness.Build'),
    'group-chat': ('fanout-binding', '.FanOut'),
    'room-recommendation': ('retrieval', '/plugins/retrieval.NewStrategy'),
    'voice-matching': ('matching', '/plugins/matching.New'),
    'math-discovery': ('search-operation', '/plugins/search.IterationPlan'),
    'data-driven-workflow': ('dynamic-dag-service', '/src/service.RegisterGraph'),
    'model-training': ('resource', '/src/resource.Budget.Acquire'),
    'quickstart': ('task-binding', '.RunTask'),
    'automated-testing': ('dag-construction', '/examples/automated-testing.matrixGraph'),
    'deep-research': ('dag-construction', '/examples/deep-research.researchGraph'),
}


def fields(site):
    return {f['Name']: f['Constant'] for f in site.get('Fields') or [] if f['Known']}


def flow_rows(rows):
    for row in rows or []:
        yield row['Kind'], row['Text']
        yield from flow_rows(row.get('Then'))
        yield from flow_rows(row.get('Else'))


def validate_sites(sites):
    ids = {s['ID']: s for s in sites}
    if len(ids) != len(sites) or not all(ids):
        raise ValueError('missing or duplicate semantic site identity')
    if any(s['Line'] <= 0 or s['Column'] <= 0 or not s['Owner'] for s in sites):
        raise ValueError('invalid source evidence')
    for site in sites:
        for link in site.get('Links') or []:
            if link['Target'] in ids:
                target = ids[link['Target']]
                if any(link[k] != target[k] for k in ('Identity', 'File', 'Line', 'Column')):
                    raise ValueError('inconsistent semantic link')
    return ids


def check_case(name, report):
    if report.get('example') != name or report.get('module') != MODULE:
        raise ValueError(f'{name}: wrong report identity')
    plan, expected_calls, gap = CASES[name]
    sites = report.get('semantics') or []
    validate_sites(sites)
    calls = {c['To'] for c in report['calls'] if c.get('Confidence') == 'typed'}
    missing = sorted(MODULE + call for call in expected_calls if MODULE + call not in calls)
    matching = []
    if plan:
        workflow, start, target = plan
        matching = [s for s in sites if s['Kind'] == 'workflow' and fields(s).get('Name') == workflow]
        if not any(any(n['Name'] == start and (target is None or
                        (n['NextKnown'] and target in (n['Next'] or []))) for n in s.get('Nodes') or []) for s in matching):
            missing.append(f'workflow {workflow}: {start}' + (f' -> {target}' if target else ''))
    extra = 0
    if name in PROJECTION:
        extra += 1
        kind, identity = PROJECTION[name]
        if not any(s['Kind'] == kind and s['Identity'] == MODULE + identity for s in sites):
            missing.append(f'projected {kind}: {identity}')
    if name in ('automated-testing', 'deep-research'):
        builder = PROJECTION[name][1]
        constructions = [s for s in sites if s['Kind'] == 'dag-construction' and s['Identity'].endswith(builder)]
        if not constructions or not any(any(f['Name'] == 'ControlFlow' for f in s.get('Fields') or []) for s in constructions):
            missing.append(f'dynamic DAG construction evidence: {builder}')
        else:
            submit = next((s for s in sites if s['Kind'] == 'dag-operation' and s['Identity'].endswith('.GraphHandle.Submit')), None)
            if not submit or not any(link['Role'] == 'Nodes' and link['Target'] in {c['ID'] for c in constructions}
                                     for link in submit.get('Links') or []):
                missing.append(f'GraphHandle.Submit Nodes -> {builder} source link')
    if name == 'auto-optimizer':
        # L3 contract: preserve the actual two-level optimizer, its child
        # workflow, candidate budget, ranking, and isolated persistence path.
        extra += 21
        workflows = [s for s in sites if s['Kind'] == 'workflow']
        def workflow_named(name):
            return next((s for s in workflows if fields(s).get('Name') == name and
                         fields(s).get('Version') == '1'), None)
        trial_plan = workflow_named('trial')
        measure_plan = workflow_named('measure')
        if not trial_plan or not any(n['Name'] == 'first' and n['NextKnown'] and
                                     n['Next'] == ['second'] for n in trial_plan.get('Nodes') or []):
            missing.append('trial@1 workflow first -> second')
        measure_node = next((n for n in (measure_plan or {}).get('Nodes') or [] if n['Name'] == 'run'), None)
        measure_id = MODULE + '/examples/auto-optimizer.measure'
        if not measure_node or not any(c['From'] == measure_node.get('Callback') and
                                       c['To'] == measure_id and c.get('Confidence') == 'typed'
                                       for c in report.get('calls') or []):
            missing.append('measure@1 child workflow run invokes isolated measure helper')
        binding = next((s for s in sites if s['Kind'] == 'search-binding' and
                        s['Identity'] == MODULE + '.BindSearch' and
                        fields(s).get('Name') == 'optimize' and fields(s).get('Version') == '1'), None)
        if not binding:
            missing.append('optimize@1 search binding')
        else:
            if not any(link['Role'] == 'Child' and link['Target'] in
                       {s['ID'] for s in sites if s is measure_plan} for link in binding.get('Links') or []):
                missing.append('optimize@1 -> measure@1 child binding')
            limit_links = [link for link in binding.get('Links') or [] if link['Role'] == 'Limits']
            limit_sites = [s for s in sites if s['ID'] in {link['Target'] for link in limit_links}]
            limit_fields = {f['Name']: f['Expression'] for s in limit_sites for f in s.get('Fields') or []}
            for field, expected in (('MaxRounds', '2'), ('MaxPerRound', '3'), ('MaxCandidates', '5'), ('RoundTimeout', 'time.Minute')):
                if field not in limit_fields or expected not in limit_fields[field]:
                    missing.append(f'optimizer limit {field}={expected}')
        strategy = next((s for s in sites if s['Kind'] == 'search-strategy' and
                         s['Identity'] == MODULE + '/src/search.Strategy' and s.get('Nodes')), None)
        callbacks = {n['Name']: n.get('Callback') for n in (strategy or {}).get('Nodes') or []}
        if not all(callbacks.get(name) for name in ('Generate', 'Update', 'Stop')):
            missing.append('Generate/Update/Stop strategy callback identities')
        else:
            callback_nodes = {n['Name']: n for n in strategy.get('Nodes') or []}
            def callback_fields(name, field):
                return [f['Expression'] for f in callback_nodes[name].get('Fields') or []
                        if f['Name'] == field]
            if not any('s.Stage == 0' in value for value in callback_fields('Generate', 'ControlFlow')):
                missing.append('Generate callback stage-zero branch')
            if not any('min(limit, len(out))' in value for value in callback_fields('Generate', 'Return')):
                missing.append('Generate callback candidate-budget truncation')
            generate_source = callback_nodes['Generate'].get('Handler') or ''
            for fragment in ('config{2, worker.Auto}', 'config{4, worker.Latency}',
                             'config{4, worker.Throughput}', 'config{8, s.Best.Config.Profile}'):
                if fragment not in generate_source:
                    missing.append('Generate candidate profile ' + fragment)
            if not any('r.Failed' in value and 'r.Cancelled' in value and 'Completed != 48' in value
                       for value in callback_fields('Update', 'ControlFlow')):
                missing.append('Update callback rejects failed, cancelled, or incomplete trials')
            if not any('s.Stage ++' in value for value in callback_fields('Update', 'StateMutation')):
                missing.append('Update callback advances search stage')
            if not any('s.Stage == 2' in value for value in callback_fields('Stop', 'Return')):
                missing.append('Stop callback terminates after two stages')
            call_edges = {}
            for edge in report.get('calls') or []:
                call_edges.setdefault(edge.get('From'), set()).add(edge.get('To'))
            reachable = set()
            pending = [callbacks['Update']]
            while pending and len(reachable) < 256:
                owner = pending.pop()
                if owner in reachable:
                    continue
                reachable.add(owner)
                pending.extend(call_edges.get(owner, set()) - reachable)
            rank_calls = [s for s in sites if s['Kind'] == 'rank' and
                          s['Identity'] == MODULE + '/src/rank.TopK' and s['Owner'] in reachable]
            if not rank_calls or not any(any(f['Name'] == 'arg2' and f['Known'] and f['Constant'] == '1'
                                             for f in s.get('Fields') or []) for s in rank_calls):
                missing.append('Update callback -> rank.TopK with K=1')
        measure_flow = next((s for s in sites if s['Kind'] == 'function-flow' and s['Identity'] == measure_id), {})
        measure_rows = list(flow_rows(measure_flow.get('Flow')))
        if ('statement', 'const n = 48') not in measure_rows:
            missing.append('isolated trial workload is exactly 48 jobs')
        if ('if', 'got != (i+1)*2') not in measure_rows:
            missing.append('trial result validates the two-step expected output')
        if ('statement', 'lat[i] = time.Since(started).Nanoseconds()') not in measure_rows:
            missing.append('trial records per-job latency samples')
        if not any(kind == 'return' and 'JobsPerSecond' in value and 'P99NS' in value
                   for kind, value in measure_rows):
            missing.append('trial returns throughput and tail-latency measurements')
        storage_ids = {s['Identity'] for s in sites if s['Kind'] == 'storage'}
        for identity, label in (
                (MODULE + '/plugins/storage/orchestration.Storage', 'orchestration storage composition'),
                (MODULE + '/plugins/storage/gorm.Store', 'GORM queue store'),
                (MODULE + '/examples/internal/demoruntime.OpenSQLite', 'SQLite database bootstrap')):
            if identity not in storage_ids:
                missing.append(label + ' for isolated optimizer trials')
        app_configs = [s for s in sites if s['Kind'] == 'configuration' and s['Identity'] == MODULE + '.Config']
        if not any(any(f['Name'] == 'Workers' and f['Known'] and f['Constant'] == '1'
                       for f in s.get('Fields') or []) for s in app_configs):
            missing.append('application worker configuration')
        if not any(any(f['Name'] == 'RecordCodec' for f in s.get('Fields') or [])
                   for s in app_configs):
            missing.append('application record codec configuration')
        worker_defaults = [s for s in sites if s['Kind'] == 'framework-default' and
                           s['Identity'] == MODULE + '/src/worker.applyWorkerDefaults']
        if not any(any(f['Name'] == 'Target' and f['Expression'] == 'cfg.Timeout' for f in s.get('Fields') or []) and
                   any(f['Name'] == 'Value' and '20' in f['Expression'] and 'time.Second' in f['Expression']
                       for f in s.get('Fields') or []) for s in worker_defaults):
            missing.append('framework worker timeout default cfg.Timeout=20s')
        recovery_defaults = [s for s in sites if s['Kind'] == 'framework-default' and
                            s['Identity'] == MODULE + '/src/recovery.Policy.Normalized']
        recovery_values = {(f['Name'], f['Expression']) for s in recovery_defaults
                           for f in s.get('Fields') or []}
        for target, expected in (('p.MaxAttempts', '3'), ('p.BaseDelay', 'time.Second'),
                                 ('p.MaxDelay', 'time.Minute')):
            if not any(name == 'Target' and value == target for name, value in recovery_values) or not any(
                    name == 'Value' and expected in value for name, value in recovery_values):
                missing.append('framework recovery default ' + target + '=' + expected)
    if name == 'data-driven-workflow':
        extra += 2
        binding = next((s for s in sites if s['Kind'] == 'definition-binding'), None)
        registration = next((s for s in sites if s['Kind'] == 'capability-registration'), None)
        service = next((s for s in sites if s['Kind'] == 'dynamic-dag-service'), None)
        descriptor = next((s for s in sites if s['Kind'] == 'configuration' and
                           s['Identity'] == MODULE + '/src/service/wire.Descriptor'), None)
        if not binding or not any(link['Role'] == 'RegisteredCapability' and
                                  link['Identity'] == MODULE + '/plugins/workflow.Registry.Register'
                                  for link in binding.get('Links') or []):
            missing.append('BindDAG registry -> registered application capability')
        if not registration or not any(link['Role'] == 'Capability' for link in registration.get('Links') or []):
            missing.append('typed capability registration')
        if not service or not any(link['Role'] == 'Descriptor' for link in service.get('Links') or []):
            missing.append('dynamic DAG service descriptor')
        if not descriptor or not {'MaxNodes', 'MaxParallel'} <= {f['Name'] for f in descriptor.get('Fields') or []}:
            missing.append('dynamic DAG service node and parallelism limits')
    if name in ('postmatch', 'streaming-etl'):
        extra += 1
        node, expected = ('match', ['decide']) if name == 'postmatch' else ('clean', [])
        if not any(n['Name'] == node and n['NextKnown'] and (n['Next'] or []) == expected
                   for s in matching for n in s.get('Nodes') or []):
            missing.append(f'known Next for {node}: {expected}')
    if name == 'streaming-etl':
        extra += 1
        if not any(n['Name'] == 'clean' and n.get('Callback') == MODULE + '/src/operation.Operation.Execute'
                   for s in matching for n in s.get('Nodes') or []):
            missing.append('clean stage invokes the bounded batch operation')
    if name == 'robot-system1':
        extra += 3
        pkg = MODULE + '/examples/robot-system1'
        # Source-bound declarations, not a lookup of stage names alone.
        wanted = [('simulate', 'Compute', pkg + '.runCases', ('replay-audit',)),
                  ('replay-audit', 'Compute', pkg + '.verify', ())]
        if not any([(node['Name'], node['Kind'], node.get('Callback'),
                     tuple(node.get('Next') or ()) if node['NextKnown'] else None)
                    for node in s.get('Nodes') or []] == wanted for s in matching):
            missing.append('closed two-stage simulate/runCases -> replay-audit/verify flow')
        # Arch audit projects direct imports within the repository. The package
        # test separately checks all production imports, including external ones.
        imports = {edge['To'] for edge in report.get('imports') or []}
        if imports != {MODULE + '/src/workflow', MODULE + '/plugins/codec/record', pkg + '/internal/reflex'}:
            missing.append('offline example imports only its local guard, Flow, and the record codec')
        if not any(row == 'return' and 'workflow.WithMaxSteps(2)' in expr
                   for site in sites if site['Kind'] == 'function-flow' and
                   site['Identity'] == pkg + '.evaluate'
                   for row, expr in flow_rows(site.get('Flow'))):
            missing.append('direct execution limited to two supervisor stages')
    if name == 'quickstart':
        extra += 1
        expected = {'normalize': ['greet', 'default'], 'greet': [], 'default': []}
        if not any({n['Name']: (n['Next'] or []) for n in s.get('Nodes') or [] if n['NextKnown']} == expected
                   for s in matching):
            missing.append('greeting workflow declares both terminal branches')
    return {'example': name, 'required_facts': len(expected_calls) + int(plan is not None) + extra,
            'missing': missing, 'partial_sites': sum(bool(s['Partial']) for s in sites),
            'dynamic_behavior_scope': gap, 'flow_contract_verified': not missing}


def evaluate(folder):
    paths = {p.parent.parent.name: p for p in folder.glob('*/architecture/architecture.json')}
    if set(paths) != set(CASES):
        raise ValueError(f'example oracle mismatch: missing={sorted(set(CASES)-set(paths))}, extra={sorted(set(paths)-set(CASES))}')
    return [check_case(name, json.loads(paths[name].read_text(encoding='utf-8'))) for name in sorted(CASES)]


def check_consumer(report):
    # Actual independent memory fixture (GOWORK=off, CGO=0), not a fake API.
    if report.get('Module') != 'example.com/memory-consumer':
        raise ValueError('not the independent memory consumer report')
    sites = report.get('Semantics') or []
    ids = validate_sites(sites)
    runs = [s for s in sites if s['Kind'] == 'task-binding' and s['Identity'] == MODULE + '.RunTask'
            and fields(s).get('Name') == 'double' and fields(s).get('Version') == '1']
    if len(runs) != 1:
        raise ValueError('expected exactly one typed double@1 declaration')
    configs = [ids[link['Target']] for link in runs[0].get('Links') or []
               if link['Role'] == 'Config' and link['Target'] in ids]
    if not any(c['Identity'] == MODULE + '.Config' and any(
            link['Role'] == 'Storage' and link['Target'] in ids and
            ids[link['Target']]['Identity'] == MODULE + '/plugins/storage/memory.Storage'
            for link in c.get('Links') or []) for c in configs):
        raise ValueError('missing RunTask -> Config -> native memory storage origin')
    if any(s['Kind'] == 'storage' and s['Identity'] != MODULE + '/plugins/storage/memory.Storage' for s in sites):
        raise ValueError('unexpected storage component in independent memory consumer')
    print('Independent memory consumer: typed double@1 -> Config -> memory.Storage verified')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('folder', type=Path, nargs='?', help='root containing example architecture directories')
    parser.add_argument('--consumer-report', type=Path, help='independent memory consumer audit JSON')
    parser.add_argument('--require-equivalence', action='store_true', help='fail if documented semantic coverage gaps remain')
    args = parser.parse_args()
    if bool(args.folder) == bool(args.consumer_report):
        parser.error('specify exactly one folder or --consumer-report')
    if args.consumer_report:
        if args.require_equivalence:
            parser.error('--require-equivalence applies to the example suite')
        check_consumer(json.loads(args.consumer_report.read_text(encoding='utf-8')))
        return 0
    results = evaluate(args.folder)
    for row in results:
        print(json.dumps(row, ensure_ascii=False, sort_keys=True))
    missing = sum(len(row['missing']) for row in results)
    dynamic = sum(bool(row['dynamic_behavior_scope']) for row in results)
    print(f'{len(results)} examples, {sum(row["required_facts"] for row in results)} required facts, {missing} missing; {dynamic} examples with documented dynamic behavior')
    return int(bool(missing) or (args.require_equivalence and bool(dynamic)))


if __name__ == '__main__':
    raise SystemExit(main())
