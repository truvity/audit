// What is this project's own in the site. Everything else of the build is in family/ (family/README.md), which is the same in
// every site of the family and is not changed here.
import { family } from './family/family.mjs';

export default {
  ...family.audit, // name, sign, colours
  // The heading of the front page, and the description of the site.
  sentence: 'A signed log of what happened and what was used.',
  repository: 'https://github.com/truvity/audit',
  branch: 'master',
  site: 'https://truvity.github.io',
  base: '/audit',
  docs: {
    source: '../docs',
    changelog: '../CHANGELOG.md',
    menu: '../docs/.nav.yaml',
    front: 'README.md',
    // These stay in the repository; docs/.nav.yaml says why. A link to one leads to GitHub.
    leftOut: [
      'decisions/',
      'requirements/',
      'plan.md',
      'release.md',
      'runbooks/README.md',
      'runbooks/rebuild-the-index.md',
      'runbooks/open-an-entry.md',
      'runbooks/rewrap-data-keys.md',
      'reference/reader-api.md',
    ],
    // What a search engine shows, where the first paragraph of a page is longer than 160 characters and would be cut.
    descriptions: {
      'changelog.md': 'What each release of audit changed. One version covers every Go library and Rust crate.',
      'examples/a-record.md': 'Check a record as the writer would: the answer for an action that the catalogue lists, and for one that it does not list.',
      'examples/one-machine.md': 'Run the released programs in containers with local servers, send one record and check the log. Only for looking at audit.',
      'guides/a-customer-leaves.md': 'Stop every use of the keys of a customer (a tenant) who leaves. The log stays whole.',
      'guides/install.md': 'Get and check the released programs, create what they need in your storage, and start a writer and a seal host.',
      'guides/keys-and-recovery.md': 'Set up the key that wraps the data keys, the key that signs the log and a recovery key, before the first record.',
      'reference/commands.md': 'Every command and flag of audit-writer, audit-seal and audit-config, from the help texts of the programs.',
      'reference/compliance-profiles.md': 'The retention floors of the profile files. The check of the floors is planned, and the files are not legal advice.',
      'runbooks/verify-a-log.md': 'Check from a copy of the files of a log that it is intact: its checkpoints are signed and its history only grew.',
      'runbooks/writer-or-witness-outage.md': 'Bring the write path back after the writer, the queue or the storage was down, and learn what was and was not lost.',
    },
  },
};
