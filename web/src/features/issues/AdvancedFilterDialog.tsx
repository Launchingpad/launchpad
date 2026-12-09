import { useRef, useState } from 'react';
import { Dialog } from '../../ui/Dialog';
import ui from '../../styles/ui.module.css';
import styles from './advancedFilter.module.css';
import {
  FIELDS,
  MAX_CHILDREN,
  MAX_DEPTH,
  MAX_URL_BYTES,
  droppedRules,
  encodedLength,
  filterProblem,
  fieldSpec,
  fromDraft,
  newRule,
  opSpec,
  rootDraft,
  type Draft,
  type FilterNode,
  type ValueOption,
  type ValueOptions,
} from './advancedFilter';

type Group = Extract<Draft, { children: Draft[] }>;

const MODES: { kind: Group['kind']; label: string }[] = [
  { kind: 'and', label: 'All of' },
  { kind: 'or', label: 'Any of' },
  { kind: 'none', label: 'None of' },
];

const splitText = (text: string): string[] =>
  text
    .split(',')
    .map((v) => v.trim())
    .filter(Boolean);

/** LAUN-361: the chosen values as chips and one list of the rest, in place of comma text. */
function ValuePicker({
  path,
  options,
  items,
  onChange,
}: {
  path: string;
  options: ValueOption[];
  items: string[];
  onChange: (items: string[]) => void;
}) {
  const addRef = useRef<HTMLSelectElement>(null);
  const [said, setSaid] = useState('');
  // A value the list does not hold (loading, deleted) shows as its raw id.
  const name = (id: string) => options.find((o) => o.id === id)?.label ?? id;
  const rest = options.filter((o) => !items.includes(o.id));
  return (
    <div className={styles.picker} role="group" aria-label={`Value ${path}`}>
      {items.map((id) => (
        <span key={id} className={styles.chip}>
          {name(id)}
          <button
            type="button"
            className={styles.chipX}
            aria-label={`Remove ${name(id)} from ${path}`}
            onClick={() => {
              onChange(items.filter((c) => c !== id));
              setSaid(`Removed ${name(id)}`);
              // The button is gone after the change: keep the focus in the rule.
              requestAnimationFrame(() => addRef.current?.focus());
            }}
          >
            x
          </button>
        </span>
      ))}
      <select
        ref={addRef}
        className={ui.select}
        aria-label={`Add value ${path}`}
        value=""
        disabled={rest.length === 0}
        onChange={(e) => {
          if (!e.target.value) return;
          onChange([...items, e.target.value]);
          setSaid(`Added ${name(e.target.value)}`);
        }}
      >
        <option value="">{items.length ? 'Add another' : 'Choose'}</option>
        {rest.map((o) => (
          <option key={o.id} value={o.id}>
            {o.label}
          </option>
        ))}
      </select>
      <span className={styles.live} role="status">
        {said}
      </span>
    </div>
  );
}

function RuleRow({
  rule,
  path,
  options,
  onChange,
  onRemove,
}: {
  path: string;
  options?: ValueOptions;
  rule: Extract<Draft, { kind: 'rule' }>;
  onChange: (d: Draft) => void;
  onRemove: () => void;
}) {
  const spec = fieldSpec(rule.field);
  const op = opSpec(rule.field, rule.op);
  const fieldOptions = options?.[rule.field];
  const pickedItems = rule.items ?? splitText(rule.text);
  return (
    <div className={styles.rule} role="group" aria-label={`Rule ${path}`}>
      <select
        className={ui.select}
        aria-label={`Field ${path}`}
        value={rule.field}
        onChange={(e) => {
          const next = fieldSpec(e.target.value);
          onChange({
            ...rule,
            field: e.target.value,
            op: next?.ops[0]?.op ?? rule.op,
            text: '',
            items: undefined,
          });
        }}
      >
        {FIELDS.map((f) => (
          <option key={f.field} value={f.field}>
            {f.label}
          </option>
        ))}
      </select>
      <select
        className={ui.select}
        aria-label={`Operator ${path}`}
        value={rule.op}
        onChange={(e) => onChange({ ...rule, op: e.target.value })}
      >
        {spec?.ops.map((o) => (
          <option key={o.op} value={o.op}>
            {o.label}
          </option>
        ))}
      </select>
      {op?.kind === 'bool' ? (
        <select
          className={ui.select}
          aria-label={`Value ${path}`}
          value={rule.text === 'false' ? 'false' : 'true'}
          onChange={(e) => onChange({ ...rule, text: e.target.value, items: undefined })}
        >
          <option value="true">true</option>
          <option value="false">false</option>
        </select>
      ) : op?.kind === 'none' ? null : op?.kind === 'list' &&
        fieldOptions &&
        (fieldOptions.length > 0 || pickedItems.length > 0) ? (
        <ValuePicker
          path={path}
          options={fieldOptions}
          items={pickedItems}
          onChange={(items) => onChange({ ...rule, items, text: items.join(', ') })}
        />
      ) : (
        <input
          className={`${ui.input} ${styles.value}`}
          aria-label={`Value ${path}`}
          placeholder={spec?.hint ?? ''}
          title={spec?.hint}
          value={rule.text}
          onChange={(e) => onChange({ ...rule, text: e.target.value, items: undefined })}
        />
      )}
      <button
        type="button"
        className={`${ui.btn} ${ui.ghost}`}
        aria-label={`Remove rule ${path}`}
        onClick={onRemove}
      >
        Remove
      </button>
    </div>
  );
}

function GroupEditor({
  group,
  path,
  depth,
  options,
  onChange,
  onRemove,
}: {
  group: Group;
  path: string;
  depth: number;
  options?: ValueOptions;
  onChange: (g: Group) => void;
  onRemove?: () => void;
}) {
  const set = (i: number, d: Draft) =>
    onChange({ ...group, children: group.children.map((c, j) => (j === i ? d : c)) });
  const del = (i: number) => onChange({ ...group, children: group.children.filter((_, j) => j !== i) });
  const full = group.children.length >= MAX_CHILDREN;
  return (
    <div
      className={`${styles.group} ${depth > 1 ? styles.nested : ''}`}
      role="group"
      aria-label={`Group ${path}`}
    >
      <div className={styles.head}>
        <select
          className={ui.select}
          aria-label={`Match ${path}`}
          value={group.kind}
          onChange={(e) => onChange({ ...group, kind: e.target.value as Group['kind'] })}
        >
          {MODES.map((m) => (
            <option key={m.kind} value={m.kind}>
              {m.label}
            </option>
          ))}
        </select>
        <span className={styles.hint}>these are true</span>
        {onRemove && (
          <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={onRemove}>
            Remove group
          </button>
        )}
      </div>
      {group.children.map((c, i) =>
        c.kind === 'rule' ? (
          <RuleRow
            key={i}
            path={`${path}.${i + 1}`}
            rule={c}
            options={options}
            onChange={(d) => set(i, d)}
            onRemove={() => del(i)}
          />
        ) : (
          <GroupEditor
            key={i}
            group={c}
            path={`${path}.${i + 1}`}
            depth={depth + 1}
            options={options}
            onChange={(g) => set(i, g)}
            onRemove={() => del(i)}
          />
        ),
      )}
      <div className={styles.actions}>
        <button
          type="button"
          className={ui.btn}
          disabled={full}
          onClick={() => onChange({ ...group, children: [...group.children, newRule()] })}
        >
          Add rule
        </button>
        {depth < MAX_DEPTH - 1 && (
          <button
            type="button"
            className={ui.btn}
            disabled={full}
            onClick={() =>
              onChange({ ...group, children: [...group.children, { kind: 'or', children: [newRule()] }] })
            }
          >
            Add group
          </button>
        )}
      </div>
    </div>
  );
}

/** LAUN-288: the advanced filter builder: one group of rules, nested groups, All / Any / None of. */
export function AdvancedFilterDialog({
  value,
  options,
  onApply,
  onClose,
}: {
  value: FilterNode | undefined;
  /** Pickers by field name (members, states, labels, projects ...); a field with none is typed as text. */
  options?: ValueOptions;
  onApply: (n: FilterNode | undefined) => void;
  onClose: () => void;
}) {
  const [root, setRoot] = useState<Group>(() => rootDraft(value) as Group);
  const built = fromDraft(root);
  const dropped = droppedRules(root);
  // The same caps as the server, so Apply never sends a filter that is refused. The link and the GET query
  // hold at most MAX_URL_BYTES (nginx refuses a longer request line), so a longer filter is not offered.
  const problem = built
    ? (filterProblem(built) ??
      (encodedLength(built) > MAX_URL_BYTES
        ? 'The filter is too long for the page link (about 3 KB). Remove some rules or values.'
        : null))
    : null;
  const apply = () => {
    if (problem) return;
    onApply(built);
    onClose();
  };
  const clear = () => {
    onApply(undefined);
    onClose();
  };
  return (
    <Dialog title="Advanced filter" width={640} onClose={onClose}>
      <GroupEditor group={root} path="1" depth={1} options={options} onChange={setRoot} />
      <p className={styles.hint}>
        &quot;is not&quot; also matches issues with no value. Where a field has no list, separate values with
        commas (a name that holds a comma cannot be used; use its id). Dates: a day (2026-11-01), a duration
        back from now (P7D is 7 days ago, P0D is now), a month (2026-11) or a quarter (2026-Q4). Priority: 0
        to 4, or none, urgent, high, medium, low.
      </p>
      {dropped.length > 0 && (
        <p className={styles.hint} role="status">
          Left out, no value: {dropped.join('; ')}.
        </p>
      )}
      {problem && (
        <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
          {problem}
        </p>
      )}
      <div className={styles.footer}>
        <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={clear}>
          Clear
        </button>
        <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={onClose}>
          Cancel
        </button>
        <button type="button" className={`${ui.btn} ${ui.primary}`} disabled={!!problem} onClick={apply}>
          Apply
        </button>
      </div>
    </Dialog>
  );
}
