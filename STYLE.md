# Code Style

This guide holds code style rules. Generated files are exempt.

## 1. Line length

Keep lines within 90 columns (a tab counts as 4).

A line holding only a URL may be longer. A leading `//`, a doc link label and quotes, brackets or punctuation around the URL are allowed:

```go
// Notifier publishes events on the subjects of the [Datapages specification].
//
// [Datapages specification]: https://github.com/romshark/datapages/blob/main/SPECIFICATION.md#signal-scoped-subject-fields
type Notifier struct {
```

To shorten a line:

- Move the parameters of a long signature to a line of their own, followed by `) results {`:

  ```go
  func (s *Service) Add(
  	ctx context.Context, actor, handle, rawURL string,
  ) (Repository, error) {
  ```

- Split a long `if` with an initializer into the statement and the `if`:

  ```go
  err := s.Delete(ctx, actor, handle, name)
  if err != nil {
  ```

- Don't break an assignment after `=`. Shorten the left side or break the right side instead:

  ```go
  seq, err := s.store.Append(ctx,
  	eventstore.NewEvent(a, typeScanStarted, e).Expect(version))
  ```

## 2. Comments

Wrap a comment in as few lines as the line length allows. Within that, break lines where a reader would pause, in this order of preference:

1. After a sentence.
2. After a comma, semicolon or colon.
3. Before a phrase that starts with a conjunction, preposition or relative pronoun, such as *and*, *that*, *with* or *of*.

Break inside a phrase, such as between *lays* and *out*, only when none of these fits. Between equal choices, keep the lines about equally long. Separate paragraphs with an empty `//` line.

```go
// repoState returns the state of the scans of a repository.
// A repository without events has the zero state.

// scanSucceeded records the findings of a scan. Its TIKs are in the object Report
// of the object store of reports, which may be gone once a later scan succeeded.

// paragraph is a run of prose comment lines laid out against the rule,
// and its text laid out by [layout].

// misfits returns the paragraphs of comments of a file
// with source src that [layout] lays out otherwise.
```

Lists, indented code, doc link definitions and directives keep their own lines.

## 3. Doc links

In comments, refer to Go identifiers with doc links: `[Name]`, `[Type.Method]`, `[Type.Field]` or `[pkg.Name]`. A doc comment may name what it documents and the parameters of its function without a link.

Link a URL with `[Text]` in the comment and a line `// [Text]: URL` at its end, as in the example of rule 1.

```go
// Last returns the last event of a, or [ErrNotFound].
func (s *Store) Last(ctx context.Context, a Aggregate) (Record, error) {
```
