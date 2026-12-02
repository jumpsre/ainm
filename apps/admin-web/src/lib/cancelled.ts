/** Thrown when the person backed out of something they were asked to confirm. Not an error to report. */
export class Cancelled extends Error {
  constructor() {
    super("cancelled");
    this.name = "Cancelled";
  }
}
