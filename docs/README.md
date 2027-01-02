# audit documentation

These documents say what audit does, how to run it and what it does not protect. audit keeps a signed log of what happened and what was used, which you can check for changes yourself.

**Early: keep no production records in it yet.**

Where to start:

- [How audit works](how-it-works.md): one picture for each case.
- [Examples](examples/a-record.md): a record that is accepted and one that is refused, and [a log that is checked](examples/a-log.md).
- [A test installation on one machine](examples/one-machine.md), with no cloud account, only for looking.
- [Install](guides/install.md).
- [What is protected and what is not](what-is-protected.md).
- [When not to use it](when-not-to-use-it.md).
- [Reference](reference/README.md) and [runbooks](runbooks/README.md).
- [Changelog](../CHANGELOG.md): what each release holds.

For people who change audit: [decision records](decisions/README.md), [requirements](requirements/README.md), [the plan](plan.md) and [releasing](release.md).
