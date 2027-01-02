// Stands in for elkjs, Mermaid's second layout engine: no diagram of the family asks for it (`layout: elk`), and it is large
// and under a licence of its own (EPL-2.0). A diagram that asks shows its source, and the browser check fails on the error.
export default class {
  layout() {
    return Promise.reject(new Error('the elk layout is not a part of this site'));
  }
}
