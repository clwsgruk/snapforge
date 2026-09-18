// Controllable requests for testing races without changing the browser target.
export const deferred = <T>(): {
  promise: Promise<T>;
  resolve: (value: T) => void;
  reject: (reason: unknown) => void;
} => {
  let resolve: (value: T) => void = () => {
    throw new Error("Promise resolver not initialized");
  };

  let reject: (reason: unknown) => void = () => {
    throw new Error("Promise rejecter not initialized");
  };

  const promise = new Promise<T>((accept, fail) => {
    resolve = accept;
    reject = fail;
  });

  return { promise, resolve, reject };
};
