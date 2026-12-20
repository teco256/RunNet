package main

// registerAPI mounts the three api.py chunks in python definition order.
// It is called twice from registerAll (root + "/api" alias), mirroring
// main.py's double-mount of the api router.
func registerAPI(r *Router) {
	registerAPI1(r)
	registerAPI2(r)
	registerAPI3(r)
}
