// Synthetic M0 snapshot. This module is the only source of issue data until M1.
export const people = {
  me: { name: 'Rani Putri', color: '#5d8a82' },
  bagus: { name: 'Bagus Santoso', color: '#a37e5b' },
  maya: { name: 'Maya Hartono', color: '#8579a3' },
  tom: { name: 'Tom Becker', color: '#64809f' },
  dewi: { name: 'Dewi Lestari', color: '#9a7486' },
  adi: { name: 'Adi Nugroho', color: '#7d8a5d' },
  sari: { name: 'Sari Wulandari', color: '#6f7fa0' },
  kevin: { name: 'Kevin Tan', color: '#8f7a62' },
  none: { name: 'Unassigned', color: '' }
};
export type Person = keyof typeof people;
export const personIds = Object.keys(people) as Person[];

export const columns = [
  { id: 'todo', name: 'To do', color: 'gray', limit: null },
  { id: 'progress', name: 'In progress', color: 'amber', limit: 5 },
  { id: 'review', name: 'In review', color: 'violet', limit: 3 },
  { id: 'done', name: 'Done', color: 'green', limit: null }
] as const;
export type Column = (typeof columns)[number];
export const epics = {
  1: { title: 'Checkout works without internet', color: 'violet' },
  2: { title: 'Stock counts stay right across branches', color: 'blue' },
  3: { title: 'Receipts customers can keep', color: 'green' },
  4: { title: 'Staff sign in with their own PIN', color: 'orange' }
};

export const sprints = {
  '24': { name: 'Sprint 24', summary: '14 Dec to 25 Dec · 3 days left' },
  '25': { name: 'Sprint 25', summary: '28 Dec to 8 Jan · Not started' },
  all: { name: 'All sprints', summary: 'All sprints and the backlog' }
};
export const snapshotDate = '2026-12-22';
export const priorities = ['Lowest', 'Low', 'Medium', 'High', 'Highest'] as const;
export const types = ['Story', 'Task', 'Bug'] as const;
export type Issue = {
  key: string;
  title: string;
  type: (typeof types)[number];
  priority: (typeof priorities)[number];
  status: Column['id'];
  assignee: Person;
  sprint: '24' | '25' | 'backlog';
  epic?: keyof typeof epics;
  points: number;
  due?: string;
  labels: string[];
  description?: string;
};

export const issues: Issue[] = [
  {
    key: 'WR-5',
    title: 'Queue sales on the device when the connection drops',
    type: 'Story',
    status: 'review',
    priority: 'Highest',
    assignee: 'bagus',
    labels: ['offline', 'checkout'],
    sprint: '24',
    points: 8,
    epic: 1,
    due: '2026-12-23',
    description:
      'When the tablet loses connection, the cashier keeps selling as normal. Each sale is saved on the device with its original time.'
  },
  {
    key: 'WR-6',
    title: 'Sync queued sales in the order they were made',
    type: 'Story',
    status: 'progress',
    priority: 'High',
    assignee: 'maya',
    labels: ['offline', 'sync'],
    sprint: '24',
    points: 5,
    epic: 1,
    due: '2026-12-24'
  },
  {
    key: 'WR-7',
    title: 'Duplicate sale appears after reconnecting twice',
    type: 'Bug',
    status: 'progress',
    priority: 'Highest',
    assignee: 'bagus',
    labels: ['sync'],
    sprint: '24',
    points: 3,
    epic: 1,
    due: '2026-12-21',
    description: 'Reconnecting a tablet twice in quick succession can submit the same sale twice.'
  },
  {
    key: 'WR-8',
    title: 'Load-test sync with 5,000 queued sales',
    type: 'Task',
    status: 'todo',
    priority: 'Medium',
    assignee: 'tom',
    labels: ['sync'],
    sprint: '25',
    points: 3,
    epic: 1,
    due: '2027-01-08'
  },
  {
    key: 'WR-9',
    title: 'Move stock between branches',
    type: 'Story',
    status: 'done',
    priority: 'High',
    assignee: 'maya',
    labels: ['stock'],
    sprint: '24',
    points: 5,
    epic: 2,
    due: '2026-12-18'
  },
  {
    key: 'WR-10',
    title: 'Low-stock alert per product',
    type: 'Story',
    status: 'review',
    priority: 'Medium',
    assignee: 'me',
    labels: ['stock', 'alerts'],
    sprint: '24',
    points: 3,
    epic: 2,
    due: '2026-12-23'
  },
  {
    key: 'WR-11',
    title: 'Stock goes negative when a refund is cancelled',
    type: 'Bug',
    status: 'todo',
    priority: 'High',
    assignee: 'maya',
    labels: ['stock', 'refunds'],
    sprint: '24',
    points: 2,
    epic: 2,
    due: '2026-12-24',
    description:
      'Cancel a refund after returning the last item to stock. The count should return to zero, but the inventory screen shows −1.'
  },
  {
    key: 'WR-12',
    title: 'Import a supplier price list from a spreadsheet',
    type: 'Story',
    status: 'todo',
    priority: 'Low',
    assignee: 'none',
    labels: ['suppliers'],
    sprint: 'backlog',
    points: 5,
    epic: 2
  },
  {
    key: 'WR-13',
    title: 'Send a receipt over WhatsApp',
    type: 'Story',
    status: 'progress',
    priority: 'High',
    assignee: 'me',
    labels: ['receipts'],
    sprint: '24',
    points: 5,
    epic: 3,
    due: '2026-12-24'
  },
  {
    key: 'WR-14',
    title: '58 mm printers cut off the tax line',
    type: 'Bug',
    status: 'todo',
    priority: 'High',
    assignee: 'tom',
    labels: ['receipts', 'printing'],
    sprint: '24',
    points: 2,
    epic: 3,
    due: '2026-12-22'
  },
  {
    key: 'WR-15',
    title: 'Choose the default receipt template',
    type: 'Task',
    status: 'done',
    priority: 'Low',
    assignee: 'me',
    labels: ['receipts'],
    sprint: '24',
    points: 1,
    epic: 3,
    due: '2026-12-17'
  },
  {
    key: 'WR-16',
    title: 'Reprint any receipt from the last 90 days',
    type: 'Story',
    status: 'todo',
    priority: 'Lowest',
    assignee: 'me',
    labels: ['receipts'],
    sprint: 'backlog',
    points: 3,
    epic: 3
  },
  {
    key: 'WR-17',
    title: 'Set a PIN for each staff member',
    type: 'Story',
    status: 'todo',
    priority: 'High',
    assignee: 'tom',
    labels: ['accounts'],
    sprint: '25',
    points: 5,
    epic: 4,
    due: '2027-01-06'
  },
  {
    key: 'WR-18',
    title: 'Show who made each sale',
    type: 'Story',
    status: 'todo',
    priority: 'Medium',
    assignee: 'maya',
    labels: ['accounts', 'reports'],
    sprint: '25',
    points: 3,
    epic: 4,
    due: '2027-01-08'
  },
  {
    key: 'WR-19',
    title: 'Write permission rules for cashier and manager',
    type: 'Task',
    status: 'progress',
    priority: 'Medium',
    assignee: 'me',
    labels: ['accounts'],
    sprint: '24',
    points: 2,
    epic: 4,
    due: '2026-12-23'
  },
  {
    key: 'WR-25',
    title: 'Update the privacy notice for 2027',
    type: 'Task',
    status: 'todo',
    priority: 'Medium',
    assignee: 'me',
    labels: ['legal'],
    sprint: '24',
    points: 1,
    due: '2026-12-31'
  },
  {
    key: 'WR-26',
    title: 'Settings page flickers on slow tablets',
    type: 'Bug',
    status: 'todo',
    priority: 'Low',
    assignee: 'none',
    labels: ['settings'],
    sprint: 'backlog',
    points: 2
  }
];
