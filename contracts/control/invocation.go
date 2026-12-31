package control

import "context"

type meshInvocationKey struct{}

// WithMeshInvocation keeps the agent's token: Wait is decided against that invocation under the Store lock.
func WithMeshInvocation(ctx context.Context, token string) context.Context {
	return context.WithValue(ctx, meshInvocationKey{}, token)
}

// MeshInvocation returns that token, "" outside an agent request.
func MeshInvocation(ctx context.Context) string {
	token, _ := ctx.Value(meshInvocationKey{}).(string)
	return token
}
